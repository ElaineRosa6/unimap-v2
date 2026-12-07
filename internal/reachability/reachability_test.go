package reachability

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// fakeResolver 让测试完全脱离真实 DNS。
type fakeResolver struct {
	byHost map[string][]string
	ptr    map[string][]string
	err    error
}

func (f fakeResolver) LookupIP(_ context.Context, host string) ([]netip.Addr, error) {
	if f.err != nil {
		return nil, f.err
	}
	raw, ok := f.byHost[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	addrs := make([]netip.Addr, 0, len(raw))
	for _, item := range raw {
		addr, err := netip.ParseAddr(item)
		if err != nil {
			continue
		}
		addrs = append(addrs, addr)
	}
	if len(addrs) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return addrs, nil
}

func (f fakeResolver) LookupAddr(_ context.Context, addr netip.Addr) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.ptr[addr.String()], nil
}

type stubResponse struct {
	status int
	body   string
	err    error
}

// stubTransport 按 URL 返回预置响应，用来精确控制"哪个协议通、返回什么页面"。
type stubTransport struct {
	byURL map[string]stubResponse
}

// countingTransport 记录 RoundTrip 被调用的次数，用来证明被拒绝的目标一次
// 请求都没发出去。
type countingTransport struct {
	inner stubTransport
	calls int
}

func (c *countingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	c.calls++
	return c.inner.RoundTrip(request)
}

func (s stubTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	configured, ok := s.byURL[request.URL.String()]
	if !ok {
		return nil, fmt.Errorf("stub 未配置 %s", request.URL)
	}
	if configured.err != nil {
		return nil, configured.err
	}
	header := http.Header{}
	header.Set("Server", "stub/1.0")
	header.Set("Content-Type", "text/html; charset=utf-8")
	return &http.Response{
		StatusCode: configured.status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(configured.body)),
		Request:    request,
	}, nil
}

func TestCheckGrades(t *testing.T) {
	okBody := `<html><head><title>门户首页</title></head><body><div>hello</div></body></html>`
	cases := []struct {
		name            string
		raw             string
		resolver        fakeResolver
		transport       stubTransport
		wantGrade       Grade
		wantReachable   bool
		wantStatusCode  int
		wantProbedURL   string
		wantErrorFilled bool
	}{
		{
			name:      "空输入不探测",
			raw:       "   ",
			resolver:  fakeResolver{byHost: map[string][]string{}},
			transport: stubTransport{byURL: map[string]stubResponse{}},
			wantGrade: GradeInvalid,
			// 输入本身不成立，所以要有错误说明，且没有任何探测结果。
			wantErrorFilled: true,
		},
		{
			name:            "没有解析结果",
			raw:             "gone.example.com",
			resolver:        fakeResolver{byHost: map[string][]string{}},
			transport:       stubTransport{byURL: map[string]stubResponse{}},
			wantGrade:       GradeUnresolved,
			wantErrorFilled: true,
		},
		{
			name: "解析到了但不通",
			raw:  "down.example.com",
			resolver: fakeResolver{byHost: map[string][]string{
				"down.example.com": {"1.1.1.1"},
			}},
			transport: stubTransport{byURL: map[string]stubResponse{
				"https://down.example.com": {err: fmt.Errorf("connection refused")},
				"http://down.example.com":  {err: fmt.Errorf("connection refused")},
			}},
			wantGrade:       GradeUnreachable,
			wantErrorFilled: true,
			wantProbedURL:   "https://down.example.com",
		},
		{
			name: "https 不通时退到 http",
			raw:  "httponly.example.com",
			resolver: fakeResolver{byHost: map[string][]string{
				"httponly.example.com": {"1.1.1.1"},
			}},
			transport: stubTransport{byURL: map[string]stubResponse{
				"https://httponly.example.com": {err: fmt.Errorf("tls: first record does not look like a TLS handshake")},
				"http://httponly.example.com":  {status: 200, body: okBody},
			}},
			wantGrade:      GradePublic,
			wantReachable:  true,
			wantStatusCode: 200,
			wantProbedURL:  "http://httponly.example.com",
		},
		{
			name: "5xx 算响应错误而不是不可达",
			raw:  "broken.example.com",
			resolver: fakeResolver{byHost: map[string][]string{
				"broken.example.com": {"1.1.1.1"},
			}},
			transport: stubTransport{byURL: map[string]stubResponse{
				"https://broken.example.com": {status: 503, body: `<html><head><title>503</title></head></html>`},
			}},
			wantGrade:      GradeRespondingError,
			wantReachable:  true,
			wantStatusCode: 503,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			prober := NewProber(
				WithResolver(testCase.resolver),
				WithTransport(testCase.transport),
			)
			result := prober.Check(context.Background(), testCase.raw)

			if result.Grade != testCase.wantGrade {
				t.Fatalf("分级不符：拿到 %q，期望 %q（依据 %q）", result.Grade, testCase.wantGrade, result.PageKindReason)
			}
			if result.Reachable != testCase.wantReachable {
				t.Fatalf("可达性不符：拿到 %v，期望 %v", result.Reachable, testCase.wantReachable)
			}
			if result.StatusCode != testCase.wantStatusCode {
				t.Fatalf("状态码不符：拿到 %d，期望 %d", result.StatusCode, testCase.wantStatusCode)
			}
			if testCase.wantProbedURL != "" && result.ProbedURL != testCase.wantProbedURL {
				t.Fatalf("实际请求的 URL 不符：拿到 %q，期望 %q", result.ProbedURL, testCase.wantProbedURL)
			}
			if testCase.wantErrorFilled && result.Error == "" {
				t.Fatalf("期望有错误说明，实际为空")
			}
		})
	}
}

func TestCheckRejectsPrivateResolutionWithoutRequest(t *testing.T) {
	transport := &countingTransport{inner: stubTransport{byURL: map[string]stubResponse{
		"https://inner.example.com": {status: 200, body: `<html><head><title>内网门户</title></head></html>`},
	}}}
	prober := NewProber(
		WithResolver(fakeResolver{
			byHost: map[string][]string{
				"inner.example.com": {"10.1.2.3", "1.1.1.1"},
			},
			ptr: map[string][]string{
				"1.1.1.1": {"ec2-1-2-3-4.us-west-2.compute.amazonaws.com."},
			},
		}),
		WithTransport(transport),
	)

	result := prober.Check(context.Background(), "inner.example.com")

	if !result.PrivateResolution {
		t.Fatalf("解析结果里有 10.1.2.3，应当标出私网解析")
	}
	if result.Reachable {
		t.Fatalf("解析到私网地址时不应发起 HTTP 请求")
	}
	if result.Grade != GradeUnreachable || result.Error == "" {
		t.Fatalf("应当判为 unreachable 并写明拒绝原因，实际 grade=%q err=%q", result.Grade, result.Error)
	}
	if transport.calls != 0 {
		t.Fatalf("私网目标不应触发任何 HTTP 请求，实际 %d 次", transport.calls)
	}
	if result.CloudHint != "" || len(result.PTR) != 0 {
		t.Fatalf("拒绝请求后不应再对内部地址做 PTR 反查，实际 ptr=%v cloud=%q", result.PTR, result.CloudHint)
	}
}

func TestCheckRejectsBlockedAddressForms(t *testing.T) {
	cases := map[string]string{
		"回环":        "127.0.0.1",
		"IPv6 回环":   "::1",
		"链路本地":      "169.254.169.254",
		"CGNAT":     "100.100.100.200",
		"IPv6 链路本地": "fe80::1",
		"未指定":       "0.0.0.0",
		"IPv6 ULA":  "fd00::1",
		"私网":        "192.168.1.10",
	}
	for name, addr := range cases {
		t.Run(name, func(t *testing.T) {
			transport := &countingTransport{inner: stubTransport{byURL: map[string]stubResponse{}}}
			prober := NewProber(
				WithResolver(fakeResolver{byHost: map[string][]string{"blocked.example.com": {addr}}}),
				WithTransport(transport),
			)
			result := prober.Check(context.Background(), "blocked.example.com")
			if !result.PrivateResolution || result.Reachable || result.Error == "" {
				t.Fatalf("%s 应被拒绝，实际 private=%v reachable=%v err=%q", addr, result.PrivateResolution, result.Reachable, result.Error)
			}
			if transport.calls != 0 {
				t.Fatalf("%s 不应触发 HTTP 请求", addr)
			}
		})
	}
}

func TestCheckRedirectToPrivateHostIsBlocked(t *testing.T) {
	prober := NewProber(
		WithResolver(fakeResolver{byHost: map[string][]string{
			"public.example.com":   {"1.1.1.1"},
			"internal.example.com": {"10.0.0.7"},
		}}),
	)
	request, err := http.NewRequest(http.MethodGet, "https://internal.example.com/", nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	if validateErr := prober.validateRequestURL(request); validateErr == nil {
		t.Fatalf("重定向到私网地址必须被拒绝")
	}
	allowed, err := http.NewRequest(http.MethodGet, "https://public.example.com/", nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	if err := prober.validateRequestURL(allowed); err != nil {
		t.Fatalf("公网地址不应被拦截：%v", err)
	}
}

func TestGuardedDialerRejectsPrivateLiteral(t *testing.T) {
	dialer := guardedDialer{inner: &net.Dialer{}, resolver: fakeResolver{byHost: map[string][]string{}}}
	if _, err := dialer.DialContext(context.Background(), "tcp", "127.0.0.1:443"); err == nil {
		t.Fatalf("拨号到回环地址必须被拒绝")
	}
	if _, err := dialer.DialContext(context.Background(), "tcp", "[fd00::1]:443"); err == nil {
		t.Fatalf("拨号到 IPv6 ULA 必须被拒绝")
	}
}

// redirectTransport 让第一跳返回 302，用来验证 CheckRedirect 会不会真的拦下
// 指向内网的第二跳。
type redirectTransport struct {
	location string
}

func (r redirectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	header := http.Header{}
	header.Set("Location", r.location)
	return &http.Response{
		StatusCode: http.StatusFound,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    request,
	}, nil
}

func TestFetchBlocksRedirectHopToPrivateHost(t *testing.T) {
	prober := NewProber(
		WithResolver(fakeResolver{byHost: map[string][]string{
			"public.example.com":   {"1.1.1.1"},
			"internal.example.com": {"10.0.0.7"},
		}}),
		WithTransport(redirectTransport{location: "http://internal.example.com/admin"}),
	)
	result := prober.Check(context.Background(), "https://public.example.com")
	if result.Reachable {
		t.Fatalf("重定向到内网地址必须失败，实际拿到了响应")
	}
	if !strings.Contains(result.Error, "10.0.0.7") {
		t.Fatalf("错误信息应说明被拦下的内网地址，实际 %q", result.Error)
	}
}

func TestCertificateFailureIsReportedButPageStillReturned(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(writer, `<html><head><title>Swagger UI</title></head><body><div id="swagger-ui"></div></body></html>`)
	}))
	defer server.Close()

	prober := NewProber(
		WithResolver(fakeResolver{byHost: map[string][]string{"127.0.0.1": {"127.0.0.1"}}}),
		withAllowPrivateTargets(),
	)
	result := prober.Check(context.Background(), server.URL)

	if !result.Reachable || result.StatusCode != 200 {
		t.Fatalf("证书不受信任也应当把页面拿回来，实际 reachable=%v status=%d err=%q", result.Reachable, result.StatusCode, result.Error)
	}
	if !result.TLSChecked || result.TLSVerified {
		t.Fatalf("TLS 应当被检查过且未通过校验，实际 checked=%v verified=%v", result.TLSChecked, result.TLSVerified)
	}
	if result.TLSError == "" {
		t.Fatalf("证书校验失败的原因必须保留")
	}
	if result.PageKind != PageAPIDoc {
		t.Fatalf("swagger-ui 页面应判为接口文档，实际 %q（依据 %q）", result.PageKind, result.PageKindReason)
	}
}

func TestCheckAllFlagsIndependentSegment(t *testing.T) {
	prober := NewProber(
		WithConcurrency(3),
		WithResolver(fakeResolver{byHost: map[string][]string{
			"a.example.com": {"1.1.1.1"},
			"b.example.com": {"1.1.1.2"},
			"c.example.com": {"2.2.2.2"},
		}}),
		WithTransport(stubTransport{byURL: map[string]stubResponse{
			"https://a.example.com": {status: 200, body: `<html><head><title>a</title></head></html>`},
			"https://b.example.com": {status: 200, body: `<html><head><title>b</title></head></html>`},
			"https://c.example.com": {status: 200, body: `<html><head><title>c</title></head></html>`},
		}}),
	)

	results := prober.CheckAll(context.Background(), []string{"a.example.com", "b.example.com", "c.example.com"})

	if len(results) != 3 {
		t.Fatalf("结果数应与输入一致，实际 %d", len(results))
	}
	if results[0].UnusualSegment || results[1].UnusualSegment {
		t.Fatalf("同段的两个域名是基线，不该被标成独立段")
	}
	if !results[2].UnusualSegment {
		t.Fatalf("2.2.2.2 与批内多数段不同，应标独立段")
	}
	if results[2].UnusualSegmentReason == "" {
		t.Fatalf("独立段必须带依据")
	}
	if !hasTag(results[2].Tags, "independent_segment") {
		t.Fatalf("独立段应同时追加 independent_segment 标签，实际 %v", results[2].Tags)
	}
	if results[0].UnusualSegmentReason != "" {
		t.Fatalf("未命中的域名不该有判定依据")
	}
}

func TestSingleDomainNeverJudgedIndependent(t *testing.T) {
	prober := NewProber(
		WithResolver(fakeResolver{byHost: map[string][]string{"solo.example.com": {"9.9.9.9"}}}),
		WithTransport(stubTransport{byURL: map[string]stubResponse{
			"https://solo.example.com": {status: 200, body: `<html><head><title>solo</title></head></html>`},
		}}),
	)

	results := prober.CheckAll(context.Background(), []string{"solo.example.com"})

	if results[0].UnusualSegment {
		t.Fatalf("批内只有一个域名时没有基线，不能判独立段")
	}
}

func TestPriorityTagsFromHostnameAndTitle(t *testing.T) {
	cases := []struct {
		name      string
		host      string
		title     string
		wantTag   string
		wantMatch bool
	}{
		{name: "带序号的测试环境段", host: "uat01.example.com", wantTag: "test_env", wantMatch: true},
		{name: "连字符分隔的测试环境段", host: "web-dev.example.com", wantTag: "test_env", wantMatch: true},
		{name: "device 不是 dev", host: "device.example.com", wantTag: "test_env", wantMatch: false},
		{name: "develop 不是 dev", host: "develop.example.com", wantTag: "test_env", wantMatch: false},
		{name: "对象存储", host: "minio.example.com", wantTag: "object_storage", wantMatch: true},
		{name: "统一认证", host: "sso.example.com", wantTag: "sso", wantMatch: true},
		{name: "敏感业务系统", host: "oa.example.com", wantTag: "sensitive_business", wantMatch: true},
		{name: "标题里的测试环境", host: "portal.example.com", title: "运维平台（测试环境）", wantTag: "test_env", wantMatch: true},
		{name: "标题里的统一认证", host: "portal.example.com", title: "统一认证中心", wantTag: "sso", wantMatch: true},
		{name: "普通域名没有重点标签", host: "www.example.com", title: "门户首页", wantTag: "test_env", wantMatch: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			body := `<html><head><title>` + testCase.title + `</title></head></html>`
			prober := NewProber(
				WithResolver(fakeResolver{byHost: map[string][]string{testCase.host: {"1.1.1.1"}}}),
				WithTransport(stubTransport{byURL: map[string]stubResponse{
					"https://" + testCase.host: {status: 200, body: body},
				}}),
			)
			result := prober.Check(context.Background(), testCase.host)

			if hasTag(result.Tags, testCase.wantTag) != testCase.wantMatch {
				t.Fatalf("标签 %s 期望命中=%v，实际标签 %v", testCase.wantTag, testCase.wantMatch, result.Tags)
			}
			if testCase.wantMatch {
				for _, tag := range result.Tags {
					if tag.Name == testCase.wantTag && tag.Reason == "" {
						t.Fatalf("标签 %s 必须带依据", testCase.wantTag)
					}
				}
			}
		})
	}
}

func TestClassifyPage(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		title      string
		body       string
		wantKind   PageKind
		wantReason string
	}{
		{name: "404", status: 404, body: `<html><head><title>管理后台</title></head></html>`, wantKind: PageNotFound, wantReason: "HTTP 404"},
		{name: "500", status: 500, body: `<html><head><title>登录</title></head></html>`, wantKind: PageError, wantReason: "HTTP 500"},
		{name: "403", status: 403, body: "", wantKind: PageForbidden, wantReason: "HTTP 403"},
		{name: "401", status: 401, body: "", wantKind: PageLogin, wantReason: "HTTP 401"},
		{name: "标题里的 swagger", status: 200, title: "Swagger UI", wantKind: PageAPIDoc},
		{name: "正文里的 swagger-ui", status: 200, title: "首页", body: `<div id="swagger-ui"></div>`, wantKind: PageAPIDoc},
		{name: "正文里的 openapi 版本", status: 200, title: "首页", body: `{"openapi": "3.0.1"}`, wantKind: PageAPIDoc},
		{name: "登录标题", status: 200, title: "XX系统登录", wantKind: PageLogin},
		{name: "登录表单", status: 200, title: "欢迎", body: `<input type="password" name="pwd">`, wantKind: PageLogin},
		{name: "管理后台标题", status: 200, title: "运维管理后台", wantKind: PageAdmin},
		{name: "没有标题也不是 HTML", status: 200, body: `{"code":0}`, wantKind: PageUnknown},
		{name: "正常页面", status: 200, title: "公司门户", body: `<html><body><div>hi</div></body></html>`, wantKind: PageNormal},
		{name: "首页带登录链接不算登录页", status: 200, title: "公司门户", body: `<html><body><a href="/login">登录</a></body></html>`, wantKind: PageNormal},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			kind, reason := classifyPage(testCase.status, testCase.title, testCase.body)
			if kind != testCase.wantKind {
				t.Fatalf("页面类型不符：拿到 %q，期望 %q（依据 %q）", kind, testCase.wantKind, reason)
			}
			if testCase.wantReason != "" && reason != testCase.wantReason {
				t.Fatalf("依据不符：拿到 %q，期望 %q", reason, testCase.wantReason)
			}
			if testCase.wantKind != PageNormal && reason == "" {
				t.Fatalf("非 normal 的判定必须给出依据")
			}
		})
	}
}

func TestExtractTitle(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "反转义实体", body: `<title>A &amp; B</title>`, want: "A & B"},
		{name: "压缩空白", body: "<title>\n  运维  平台\n</title>", want: "运维 平台"},
		{name: "没有标题返回空串", body: `<h1>标题在这</h1>`, want: ""},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := extractTitle(testCase.body); got != testCase.want {
				t.Fatalf("标题不符：拿到 %q，期望 %q", got, testCase.want)
			}
		})
	}
}

func TestParseTarget(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantHost  string
		wantURLs  []string
		wantError bool
	}{
		{name: "裸域名 https 优先 http 兜底", raw: "example.com", wantHost: "example.com", wantURLs: []string{"https://example.com", "http://example.com"}},
		{name: "带路径保留路径", raw: "example.com/a?b=1", wantHost: "example.com", wantURLs: []string{"https://example.com/a?b=1", "http://example.com/a?b=1"}},
		{name: "带端口只留主机名做解析", raw: "https://example.com:8443/x", wantHost: "example.com", wantURLs: []string{"https://example.com:8443/x"}},
		{name: "写了 http 就不试 https", raw: "http://example.com", wantHost: "example.com", wantURLs: []string{"http://example.com"}},
		{name: "空输入报错", raw: "  ", wantError: true},
		{name: "单个词不当域名", raw: "intranet", wantError: true},
		{name: "不支持的协议", raw: "ftp://example.com", wantError: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			parsed, err := parseTarget(testCase.raw)
			if testCase.wantError {
				if err == nil {
					t.Fatalf("期望报错，实际拿到 host=%q urls=%v", parsed.host, parsed.urls)
				}
				return
			}
			if err != nil {
				t.Fatalf("不该报错：%v", err)
			}
			if parsed.host != testCase.wantHost {
				t.Fatalf("主机名不符：拿到 %q，期望 %q", parsed.host, testCase.wantHost)
			}
			if strings.Join(parsed.urls, ",") != strings.Join(testCase.wantURLs, ",") {
				t.Fatalf("候选 URL 不符：拿到 %v，期望 %v", parsed.urls, testCase.wantURLs)
			}
		})
	}
}

func TestFirstPublicSegment(t *testing.T) {
	cases := []struct {
		name   string
		ips    []string
		want   string
		wantOK bool
	}{
		{name: "公网 IPv4", ips: []string{"1.2.3.4"}, want: "1.2.3.0/24", wantOK: true},
		{name: "跳过私网取第一个公网", ips: []string{"10.0.0.1", "8.8.8.8"}, want: "8.8.8.0/24", wantOK: true},
		{name: "IPv6 不参与", ips: []string{"2400:3200::1"}, wantOK: false},
		{name: "解析失败不参与", ips: []string{"not-an-ip"}, wantOK: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := firstPublicSegment(testCase.ips)
			if ok != testCase.wantOK || got != testCase.want {
				t.Fatalf("段不符：拿到 (%q,%v)，期望 (%q,%v)", got, ok, testCase.want, testCase.wantOK)
			}
		})
	}
}

func hasTag(tags []Tag, name string) bool {
	for _, tag := range tags {
		if tag.Name == name {
			return true
		}
	}
	return false
}

func TestIsPrivateCoversReservedPrefixes(t *testing.T) {
	for _, raw := range []string{"0.0.0.1", "100.100.100.200", "198.18.0.1", "240.0.0.1", "::1", "fc00::1"} {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if !isPrivate(addr) {
			t.Fatalf("expected isPrivate(%s) == true", raw)
		}
	}
}
