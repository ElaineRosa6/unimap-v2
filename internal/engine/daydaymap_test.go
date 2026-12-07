package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dayDayMapRequest 是假上游记下来的一次请求，用来断言请求构造。
type dayDayMapRequest struct {
	method   string
	path     string
	apiKey   string
	page     float64
	pageSize float64
	keyword  string
}

// dayDayMapUpstream 是一个假 DayDayMap 上游：HTTP 状态与响应体里的 code 分开控制，
// 因为上游"HTTP 200 + 业务码失败"的形态正是要覆盖的地方。
type dayDayMapUpstream struct {
	status int
	body   string
	calls  int
	last   dayDayMapRequest
}

func (u *dayDayMapUpstream) handle(w http.ResponseWriter, r *http.Request) {
	u.calls++
	raw, _ := io.ReadAll(r.Body)
	var decoded struct {
		Page     float64 `json:"page"`
		PageSize float64 `json:"page_size"`
		Keyword  string  `json:"keyword"`
	}
	_ = json.Unmarshal(raw, &decoded)
	keyword, _ := base64.StdEncoding.DecodeString(decoded.Keyword)
	u.last = dayDayMapRequest{
		method:   r.Method,
		path:     r.URL.Path,
		apiKey:   r.Header.Get("api-key"),
		page:     decoded.Page,
		pageSize: decoded.PageSize,
		keyword:  string(keyword),
	}
	status := u.status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(u.body))
}

func newDayDayMapUpstream(t *testing.T, upstream *dayDayMapUpstream) *DayDayMapAdapter {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(upstream.handle))
	t.Cleanup(server.Close)
	adapter := NewDayDayMapAdapterWithBaseURL("dailymap_key", server.URL)
	return adapter
}

// dayDayMapFixture 是一条资产的形状，照 2026-09-19 对 ip="8.8.8.8" 的实测响应写
// （长字段只取开头，字段名与类型与真实报文一致）。
const dayDayMapFixture = `{
  "code": 200,
  "msg": "检索成功",
  "data": {
    "list": [
      {
        "asn": "AS15169",
        "asn_org": "GOOGLE",
        "banner": "",
        "cert": "ec059aea796303c80af8d20afbb29640  2026-08-10T08:39:58.000000+8:00 C=US,O=Google Trust Services,CN=WE1",
        "cert_selfsigned": null,
        "city": "Mountain View",
        "continent": "北美洲",
        "country": "美国",
        "country_code": "US",
        "device": null,
        "domain": null,
        "header": "HTTP/2 302 \r\nlocation: https://dns.google/\r\n",
        "icon_md5": "cbc0168713777ee346ab9548f44f4f05",
        "icp_reg_name": null,
        "industry": [],
        "ip": "8.8.8.8",
        "is_ipv6": false,
        "is_website": true,
        "isp": "谷歌公司",
        "lang": null,
        "latitude": 37.386051,
        "longitude": -122.083847,
        "os": null,
        "port": 443,
        "postal_code": "94041",
        "product": ["HTTP/3"],
        "protocol": "tcp",
        "province": "California",
        "server": "HTTP server (unknown);scaffolding on HTTPServer2",
        "service": "https",
        "ssl": {"alternative_name": ["DNS:dns.google", "DNS:8888.google"]},
        "tags": ["Anycast"],
        "time_stamp": "2026-09-12T02:42:52.000000+08:00",
        "title": "Google Public DNS",
        "url": "https://8.8.8.8",
        "upstream_new_field": {"nested": 1}
      }
    ],
    "total": 13031,
    "page": 1,
    "page_size": 3
  }
}`

// 请求构造是这台引擎最容易写错的地方：关键词要 base64、页码与页宽是数字、
// 凭据走 api-key 头。
func TestDayDayMapSearchBuildsBase64KeywordRequest(t *testing.T) {
	upstream := &dayDayMapUpstream{body: dayDayMapFixture}
	adapter := newDayDayMapUpstream(t, upstream)
	require.NoError(t, adapter.Authenticate(context.Background()))

	query := `ip.country="中国" && ip.port="443"`
	result, err := adapter.Search(context.Background(), query, SearchOptions{Page: 2, PageSize: 5})
	require.NoError(t, err)

	assert.Equal(t, http.MethodPost, upstream.last.method)
	assert.Equal(t, "/api/v1/raymap/search/all", upstream.last.path)
	assert.Equal(t, "dailymap_key", upstream.last.apiKey)
	assert.Equal(t, query, upstream.last.keyword, "关键词要 base64 后再提交，上游解出来必须是原句")
	assert.Equal(t, float64(2), upstream.last.page)
	assert.Equal(t, float64(5), upstream.last.pageSize)

	require.Len(t, result.Assets, 1)
	asset := result.Assets[0]
	assert.Equal(t, "8.8.8.8", asset.IP)
	assert.Equal(t, 443, asset.Port)
	assert.Equal(t, "https", asset.Protocol, "有 service 时用 service，协议原文留在 extra")
	assert.Equal(t, "daydaymap_8.8.8.8_443", asset.ID)
	assert.Equal(t, "Google Public DNS", asset.Title)
	assert.Equal(t, "HTTP server (unknown);scaffolding on HTTPServer2", asset.Server)
	assert.Equal(t, "https://8.8.8.8", asset.URL)
	assert.Contains(t, asset.Header, "location: https://dns.google/")
	assert.Equal(t, "daydaymap", asset.Source)
	assert.Equal(t, "美国", asset.Extra["country"])
	assert.Equal(t, "US", asset.Extra["country_code"])
	assert.Equal(t, "AS15169", asset.Extra["asn"])
	assert.Equal(t, "GOOGLE", asset.Extra["asn_org"])
	assert.Equal(t, "tcp", asset.Extra["transport_protocol"])
	assert.Equal(t, []string{"HTTP/3"}, asset.Extra["product"])
	assert.Equal(t, []string{"Anycast"}, asset.Extra["tags"])
	assert.Equal(t, false, asset.Extra["is_ipv6"])
	assert.Equal(t, 2, result.Pagination.Page)
	assert.Equal(t, 5, result.Pagination.PageSize)
	assert.Equal(t, 13031, result.Pagination.UpstreamTotal)
	assert.True(t, result.Pagination.UpstreamTotalKnown)
}

// ssl 与未声明的上游字段都要留痕：前者原样保留（上游结构会变），后者进 unknown。
func TestDayDayMapKeepsSSLAndUnknownFields(t *testing.T) {
	upstream := &dayDayMapUpstream{body: dayDayMapFixture}
	adapter := newDayDayMapUpstream(t, upstream)

	result, err := adapter.Search(context.Background(), `ip="8.8.8.8"`, SearchOptions{})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	extra := result.Assets[0].Extra

	encoded, err := json.Marshal(extra["ssl"])
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "dns.google")

	unknown, ok := extra["unknown"].(map[string]json.RawMessage)
	require.True(t, ok, "未声明的上游字段要留在 unknown 里")
	assert.Contains(t, string(unknown["upstream_new_field"]), "nested")
}

// 上游对敏感端口做掩码脱敏（如 "4****"）：解析不出数字时按未知处理，但原文要留，
// 整条资产也不能因此被丢掉。
func TestDayDayMapMaskedPortKeepsRawValue(t *testing.T) {
	body := `{"code":200,"msg":"检索成功","data":{"list":[{"ip":"203.0.113.5","port":"4****","protocol":"tcp","service":"https"}],"total":1}}`
	upstream := &dayDayMapUpstream{body: body}
	adapter := newDayDayMapUpstream(t, upstream)

	result, err := adapter.Search(context.Background(), `ip="203.0.113.5"`, SearchOptions{})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1, "端口解析不出来不等于这条资产没价值")
	assert.Equal(t, 0, result.Assets[0].Port)
	assert.Equal(t, "4****", result.Assets[0].Extra["port_raw"])
}

// 上游没有 total 时是"未知"，不是"零条匹配"。
func TestDayDayMapMissingTotalIsUnknownNotZero(t *testing.T) {
	body := `{"code":200,"msg":"检索成功","data":{"list":[]}}`
	upstream := &dayDayMapUpstream{body: body}
	adapter := newDayDayMapUpstream(t, upstream)

	result, err := adapter.Search(context.Background(), `ip="203.0.113.5"`, SearchOptions{})
	require.NoError(t, err)
	assert.Empty(t, result.Assets)
	assert.False(t, result.Pagination.UpstreamTotalKnown, "上游没给 total 就不能说'确实没有'")
}

// HTTP 200 + 业务码失败是上游的常态：2001 换 Key 有用、2004 换有积分的 Key 有用、
// 2003 是会员档位（换同档位没用）、2002/2005/2006 与凭据无关。
func TestDayDayMapBusinessCodesClassifyCredentials(t *testing.T) {
	cases := []struct {
		code      int
		wantKind  CredentialFailureKind
		wantRotat bool
	}{
		{2001, FailureInvalidCredential, true},
		{2004, FailureQuotaExhausted, true},
		{2003, FailureForbidden, false},
		{2002, FailureUpstream, false},
		{2005, FailureUpstream, false},
		{2006, FailureUpstream, false},
	}
	for _, testCase := range cases {
		t.Run(fmt.Sprint(testCase.code), func(t *testing.T) {
			body := fmt.Sprintf(`{"code":%d,"msg":"上游说明","data":{}}`, testCase.code)
			upstream := &dayDayMapUpstream{body: body}
			adapter := newDayDayMapUpstream(t, upstream)

			_, err := adapter.Search(context.Background(), `ip="8.8.8.8"`, SearchOptions{})
			require.Error(t, err)
			failed := ClassifyCredentialFailure("daydaymap", err)
			require.NotNil(t, failed)
			assert.Equal(t, testCase.wantKind, failed.Kind)
			assert.Equal(t, testCase.wantRotat, failed.AnotherMemberMayHelp())
			assert.Contains(t, err.Error(), fmt.Sprintf("code %d", testCase.code))
			assert.Contains(t, err.Error(), "上游说明", "上游原话要带给使用者")
			if testCase.code == 2005 {
				assert.Contains(t, err.Error(), "10000", "2005 要说清上游只给前一万条")
			}
		})
	}
}

// 上游 5xx 与超时说明不了凭据的问题：池子不该因此换 Key。
func TestDayDayMapHTTPErrorIsNotCredentialFailure(t *testing.T) {
	upstream := &dayDayMapUpstream{status: http.StatusServiceUnavailable, body: "upstream down"}
	adapter := newDayDayMapUpstream(t, upstream)

	_, err := adapter.Search(context.Background(), `ip="8.8.8.8"`, SearchOptions{})
	require.Error(t, err)
	failed := ClassifyCredentialFailure("daydaymap", err)
	require.NotNil(t, failed)
	assert.Equal(t, FailureUpstream, failed.Kind)
	assert.False(t, failed.AnotherMemberMayHelp())
}

// 额度端点不存在：如实说"上游不提供"，不编数字，也不为此打上游。
func TestDayDayMapQuotaReportsUpstreamHasNoEndpoint(t *testing.T) {
	upstream := &dayDayMapUpstream{body: dayDayMapFixture}
	adapter := newDayDayMapUpstream(t, upstream)

	status, err := adapter.GetQuota(context.Background())
	require.NoError(t, err)
	assert.True(t, status.HasAPIKey)
	assert.False(t, status.BalanceKnown)
	assert.Zero(t, status.APIKeyBalance)
	assert.Contains(t, status.Error, "上游")
	assert.Zero(t, upstream.calls, "查额度不该顺手打一次上游")
}

// 空查询当场拒绝，不发一次必然失败的请求。
func TestDayDayMapEmptyQueryIsRejected(t *testing.T) {
	upstream := &dayDayMapUpstream{body: dayDayMapFixture}
	adapter := newDayDayMapUpstream(t, upstream)

	_, err := adapter.Search(context.Background(), "  ", SearchOptions{})
	require.Error(t, err)
	assert.Zero(t, upstream.calls)
}

// 未声明的上游键不能只躺在嵌套的 unknown 里：correlationFingerprints 从 Extra
// 顶层按键名找 cert / icon，埋在两层下面的值它够不着——上游哪天新加一个
// icon_sha256，照样等于没发。
//
// 探针实测（2026-10-13）：改造之前 Extra 里只有嵌套的 unknown，未声明的键
// 一个都扁平不可见。
func TestDayDayMapKeepsUnknownFieldsFlatAsWellAsNested(t *testing.T) {
	body := `{"code":200,"msg":"检索成功","data":{"list":[{
		"ip":"203.0.113.5","port":443,"protocol":"tcp","service":"https",
		"domain":"example.com","title":"T","server":"nginx",
		"cert":"ddm-cert-value","icon_md5":"ddm-icon-value",
		"upstream_new_field":"flat-value",
		"icon_sha256":{"nested":"object"}
	}],"total":1}}`
	upstream := &dayDayMapUpstream{body: body}
	adapter := newDayDayMapUpstream(t, upstream)

	result, err := adapter.Search(context.Background(), `ip="203.0.113.5"`, SearchOptions{})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	extra := result.Assets[0].Extra

	// 已声明的两个指纹本来就是扁平的，不能被这一步改坏。
	if extra["cert"] != "ddm-cert-value" {
		t.Errorf("Extra[cert] = %#v, want ddm-cert-value", extra["cert"])
	}
	if extra["icon_md5"] != "ddm-icon-value" {
		t.Errorf("Extra[icon_md5] = %#v, want ddm-icon-value", extra["icon_md5"])
	}

	// 未声明的标量键扁平可见。
	if extra["upstream_new_field"] != "flat-value" {
		t.Errorf("Extra[upstream_new_field] = %#v, want flat-value", extra["upstream_new_field"])
	}
	// 未声明的对象键也扁平占一个位（值是 map，correlationFingerprints 会拒绝它，
	// 但至少它在那里，看得见）。
	if _, ok := extra["icon_sha256"]; !ok {
		t.Error("Extra[icon_sha256] 没了：未声明的上游键要扁平并进来")
	}

	// 嵌套的 unknown 保留，供人工核对；扁平不等于替换。
	unknown, ok := extra["unknown"].(map[string]json.RawMessage)
	require.True(t, ok, "嵌套的原始留痕不能丢")
	assert.Contains(t, string(unknown["upstream_new_field"]), "flat-value")
}
