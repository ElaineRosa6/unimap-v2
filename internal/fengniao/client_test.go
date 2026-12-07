package fengniao

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTestClient 把 base_url 指到假上游，并配好给定的槽位。
func newTestClient(t *testing.T, server *httptest.Server, keys ...Key) *Client {
	t.Helper()
	return NewClient(Config{Enabled: true, BaseURL: server.URL, Keys: keys, Timeout: 5 * time.Second})
}

func key(id, secret string) Key { return Key{ID: id, APIKey: secret} }

func writeJSON(t *testing.T, w http.ResponseWriter, payload string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write([]byte(payload)); err != nil {
		t.Fatalf("写入假上游响应失败: %v", err)
	}
}

const searchOKBody = `{"code":20000,"msg":"成功","data":[` +
	`{"entid":"757HLcSHedY","entName":"腾讯云计算（北京）有限责任公司","entStatus":"在营","dataType":"company_basic","entPic":"https://example.invalid/logo.png"},` +
	`{"entid":"nU5oY6rkTjj","entName":"深圳市腾讯网域计算机网络有限公司","entStatus":"在营","dataType":"company_basic"}` +
	`],"success":true}`

func TestSearchParsesCandidates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/skills/searchHint" {
			t.Errorf("路径应为 searchHint，实际 %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("key"); got != "腾讯" {
			t.Errorf("关键词应原样发出，实际 %q", got)
		}
		if got := r.URL.Query().Get("apikey"); got != "secret-1" {
			t.Errorf("apikey 应通过 URL 参数发出，实际 %q", got)
		}
		writeJSON(t, w, searchOKBody)
	}))
	defer server.Close()

	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Search(context.Background(), " 腾讯 ")
	if err != nil {
		t.Fatalf("搜索不应失败: %v", err)
	}
	if result.Outcome != OutcomeOK {
		t.Errorf("命中两家时应为 ok，实际 %s", result.Outcome)
	}
	if result.Keyword != "腾讯" {
		t.Errorf("关键词应去掉首尾空白，实际 %q", result.Keyword)
	}
	if len(result.Candidates) != 2 {
		t.Fatalf("候选应为 2 家，实际 %d", len(result.Candidates))
	}
	if result.Candidates[0].EntID != "757HLcSHedY" || result.Candidates[0].Name != "腾讯云计算（北京）有限责任公司" {
		t.Errorf("候选字段没有按上游键名解析: %+v", result.Candidates[0])
	}
	if result.Candidates[0].Status != "在营" {
		t.Errorf("经营状态应取 entStatus，实际 %q", result.Candidates[0].Status)
	}
	if result.KeyID != "fengniao#0" {
		t.Errorf("应报告使用的槽位，实际 %q", result.KeyID)
	}
}

func TestSearchEmptyDataIsNoMatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":[],"success":true}`)
	}))
	defer server.Close()

	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Search(context.Background(), "不存在的企业")
	if err != nil {
		t.Fatalf("空结果不是失败: %v", err)
	}
	if result.Outcome != OutcomeNoMatch {
		t.Errorf("上游明确回空时应为 no_match，实际 %s", result.Outcome)
	}
	if len(result.Candidates) != 0 {
		t.Errorf("不应有候选，实际 %d", len(result.Candidates))
	}
}

func TestFetchNormalizesBothShapes(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantRecords int
		wantTotal   int
		wantOutcome Outcome
	}{
		{
			name:        "对象形态（实测 B1）",
			body:        `{"code":20000,"msg":"成功","data":{"apiData":{"entName":"腾讯云计算（北京）有限责任公司","entid":"757HLcSHedY","regConcat":"104250万元人民币"},"totalCount":0},"success":true}`,
			wantRecords: 1,
			wantTotal:   0,
			wantOutcome: OutcomeOK,
		},
		{
			name:        "数组形态（实测 B2）",
			body:        `{"code":20000,"msg":"成功","data":{"apiData":[{"shaName":"深圳市腾讯企业管理有限公司","fundedRatio":"100%"},{"shaName":"李四","fundedRatio":"0%"}],"totalCount":2},"success":true}`,
			wantRecords: 2,
			wantTotal:   2,
			wantOutcome: OutcomeOK,
		},
		{
			name:        "空数组",
			body:        `{"code":20000,"msg":"成功","data":{"apiData":[],"totalCount":0},"success":true}`,
			wantRecords: 0,
			wantOutcome: OutcomeEmpty,
		},
		{
			name:        "apiData 为 null",
			body:        `{"code":20000,"msg":"成功","data":{"apiData":null,"totalCount":0},"success":true}`,
			wantRecords: 0,
			wantOutcome: OutcomeEmpty,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/skills/dataDimension" {
					t.Errorf("路径应为 dataDimension，实际 %s", r.URL.Path)
				}
				if got := r.URL.Query().Get("version"); got != "B1" {
					t.Errorf("维度应以 version 参数发出，实际 %q", got)
				}
				if got := r.URL.Query().Get("entid"); got != "757HLcSHedY" {
					t.Errorf("entid 应原样发出，实际 %q", got)
				}
				writeJSON(t, w, testCase.body)
			}))
			defer server.Close()

			dimension, err := ParseDimension("B1")
			if err != nil {
				t.Fatalf("B1 应是合法维度: %v", err)
			}
			result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Fetch(context.Background(), "757HLcSHedY", dimension)
			if err != nil {
				t.Fatalf("取值不应失败: %v", err)
			}
			if len(result.Records) != testCase.wantRecords {
				t.Errorf("记录数应为 %d，实际 %d", testCase.wantRecords, len(result.Records))
			}
			if result.RecordCount != testCase.wantRecords {
				t.Errorf("record_count 应为 %d，实际 %d", testCase.wantRecords, result.RecordCount)
			}
			if result.UpstreamTotal != testCase.wantTotal {
				t.Errorf("upstream_total 应为 %d，实际 %d", testCase.wantTotal, result.UpstreamTotal)
			}
			if result.Outcome != testCase.wantOutcome {
				t.Errorf("判定应为 %s，实际 %s", testCase.wantOutcome, result.Outcome)
			}
		})
	}
}

func TestFetchKeepsUpstreamFieldNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":{"entName":"深圳市腾讯计算机系统有限公司","nicName":"信息传输、软件和信息技术服务业-软件和信息技术服务业-其他信息技术服务业","opScope":"软件开发"},"totalCount":0},"success":true}`)
	}))
	defer server.Close()

	dimension, _ := ParseDimension("biz_basic_info")
	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Fetch(context.Background(), "abc", dimension)
	if err != nil {
		t.Fatalf("取值不应失败: %v", err)
	}
	if result.Dimension != "B1" || result.DimensionLabel != "企业基本信息" || result.Group != "basic" {
		t.Errorf("维度元信息应随结果返回，实际 %+v", result)
	}
	if result.CompanyName != "深圳市腾讯计算机系统有限公司" {
		t.Errorf("应取 entName 作为企业全称，实际 %q", result.CompanyName)
	}
	record := result.Records[0]
	if record["nicName"] != "信息传输、软件和信息技术服务业-软件和信息技术服务业-其他信息技术服务业" {
		t.Errorf("上游字段名应原样保留，实际 %v", record["nicName"])
	}
}

func TestErrorCodesAreClassified(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantOutcome Outcome
		wantInvalid bool
	}{
		{name: "8888 数据维度不存在", body: `{"code":8888,"msg":"数据维度不存在","data":null,"success":false}`, wantInvalid: true},
		{name: "8888 企业ID解析失败", body: `{"code":8888,"msg":"企业ID解析失败","data":null,"success":false}`, wantInvalid: true},
		{name: "9999 key 不合法", body: `{"code":9999,"msg":"apikey不合法","data":null,"success":false}`, wantOutcome: OutcomeAuthError},
		{name: "9999 额度用尽", body: `{"code":9999,"msg":"访问已达上限","data":null,"success":false}`, wantOutcome: OutcomeQuotaExhausted},
		{name: "HTTP 429", status: http.StatusTooManyRequests, body: `{"code":9999,"msg":"访问已达上限","data":null,"success":false}`, wantOutcome: OutcomeRateLimited},
		{name: "HTTP 500", status: http.StatusInternalServerError, body: "upstream exploded", wantOutcome: OutcomeUpstreamError},
		{name: "非 JSON 响应", body: "<html>oops</html>", wantOutcome: OutcomeUpstreamError},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if testCase.status != 0 {
					w.WriteHeader(testCase.status)
				}
				writeJSON(t, w, testCase.body)
			}))
			defer server.Close()

			_, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Search(context.Background(), "腾讯")
			if err == nil {
				t.Fatal("这些响应都应报错，不能当成查不到")
			}
			var invalid *InvalidInputError
			if testCase.wantInvalid {
				if !errors.As(err, &invalid) {
					t.Fatalf("应判定为参数错误，实际 %v", err)
				}
				return
			}
			if errors.As(err, &invalid) {
				t.Fatalf("不应判定为参数错误，实际 %v", err)
			}
			if got := OutcomeOf(err); got != testCase.wantOutcome {
				t.Errorf("判定应为 %s，实际 %s（%v）", testCase.wantOutcome, got, err)
			}
			if strings.Contains(err.Error(), "secret-1") {
				t.Errorf("错误信息不应回显凭据: %v", err)
			}
		})
	}
}

func TestCallRotatesOnlyOnCredentialFailures(t *testing.T) {
	cases := []struct {
		name         string
		body         string
		wantOutcome  Outcome
		wantRequests int
		wantKeyID    string
	}{
		{
			name:         "第一把被拒绝时换第二把（第二把返回空数据，判定是 empty 而非失败）",
			body:         "",
			wantOutcome:  OutcomeEmpty,
			wantRequests: 2,
			wantKeyID:    "fengniao#1",
		},
		{
			name:         "额度用尽也换下一把（同账号多 Key 共用额度，由上游判定）",
			body:         "quota",
			wantOutcome:  OutcomeEmpty,
			wantRequests: 2,
			wantKeyID:    "fengniao#1",
		},
		{
			name:         "参数错误不换 Key",
			body:         "invalid",
			wantOutcome:  "",
			wantRequests: 1,
			wantKeyID:    "",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				usedKey := r.URL.Query().Get("apikey")
				requests = append(requests, usedKey)
				if usedKey == "secret-1" {
					switch testCase.body {
					case "quota":
						writeJSON(t, w, `{"code":9999,"msg":"访问已达上限","data":null,"success":false}`)
					case "invalid":
						writeJSON(t, w, `{"code":8888,"msg":"企业ID解析失败","data":null,"success":false}`)
					default:
						writeJSON(t, w, `{"code":9999,"msg":"apikey不合法","data":null,"success":false}`)
					}
					return
				}
				writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[],"totalCount":0},"success":true}`)
			}))
			defer server.Close()

			dimension, _ := ParseDimension("B1")
			result, err := newTestClient(t, server,
				key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2"),
			).Fetch(context.Background(), "entid", dimension)
			if testCase.wantOutcome == "" {
				if err == nil {
					t.Fatal("参数错误应报错")
				}
			} else {
				if err != nil {
					t.Fatalf("轮换后应成功: %v", err)
				}
				if result.Outcome != testCase.wantOutcome {
					t.Errorf("判定应为 %s，实际 %s", testCase.wantOutcome, result.Outcome)
				}
				if result.KeyID != testCase.wantKeyID {
					t.Errorf("应报告实际使用的槽位 %s，实际 %s", testCase.wantKeyID, result.KeyID)
				}
			}
			if len(requests) != testCase.wantRequests {
				t.Errorf("上游请求数应为 %d，实际 %d（%v）", testCase.wantRequests, len(requests), requests)
			}
		})
	}
}

func TestAllKeysRejectedReportsEverySlot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":9999,"msg":"apikey不合法","data":null,"success":false}`)
	}))
	defer server.Close()

	_, err := newTestClient(t, server, key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2")).Search(context.Background(), "腾讯")
	if err == nil {
		t.Fatal("全部槽位失败时应报错")
	}
	if got := OutcomeOf(err); got != OutcomeAuthError {
		t.Errorf("判定应为 auth_error，实际 %s", got)
	}
	if !strings.Contains(err.Error(), "2") {
		t.Errorf("错误信息应说明所有槽位都失败: %v", err)
	}
}

func TestTransportFailuresDoNotRotate(t *testing.T) {
	// 计数器会被假上游的 handler goroutine 与测试 goroutine 同时读写：本用例让客户端
	// 超时，请求走不完一次完整往返，两边之间没有 happens-before 关系，所以用原子量。
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		time.Sleep(200 * time.Millisecond)
		// 客户端此时已经超时断开，写入多半会失败；本用例数的是请求次数，不是这次响应。
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(searchOKBody))
	}))
	defer server.Close()

	client := NewClient(Config{
		Enabled: true, BaseURL: server.URL, Timeout: 50 * time.Millisecond,
		Keys: []Key{key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2")},
	})
	_, err := client.Search(context.Background(), "腾讯")
	if err == nil {
		t.Fatal("超时应报错")
	}
	if got := OutcomeOf(err); got != OutcomeTimeout {
		t.Errorf("判定应为 timeout，实际 %s（%v）", got, err)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("超时不是凭据问题，不该换 Key，实际请求 %d 次", got)
	}
}

func TestCanceledContextIsReportedAsCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		writeJSON(t, w, searchOKBody)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Search(ctx, "腾讯")
	if err == nil {
		t.Fatal("取消应报错")
	}
	if got := OutcomeOf(err); got != OutcomeCanceled {
		t.Errorf("判定应为 canceled，实际 %s（%v）", got, err)
	}
}

func TestQueryResolvesSubject(t *testing.T) {
	cases := []struct {
		name          string
		candidates    string
		keyword       string
		wantOutcome   Outcome
		wantEntID     string
		wantCandidLen int
	}{
		{
			name:        "唯一候选自动选定",
			candidates:  `[{"entid":"only-1","entName":"深圳市腾讯计算机系统有限公司","entStatus":"在营"}]`,
			keyword:     "腾讯",
			wantOutcome: OutcomeOK,
			wantEntID:   "only-1",
		},
		{
			name:          "多家候选但不完全同名时报 ambiguous",
			candidates:    `[{"entid":"a-1","entName":"腾讯云计算（北京）有限责任公司"},{"entid":"b-1","entName":"深圳市腾讯网域计算机网络有限公司"}]`,
			keyword:       "腾讯",
			wantOutcome:   OutcomeAmbiguous,
			wantEntID:     "",
			wantCandidLen: 2,
		},
		{
			name:        "多家候选里有一个完全同名时自动选定",
			candidates:  `[{"entid":"a-1","entName":"腾讯云计算（北京）有限责任公司"},{"entid":"b-1","entName":"深圳市腾讯计算机系统有限公司"}]`,
			keyword:     "深圳市腾讯计算机系统有限公司",
			wantOutcome: OutcomeOK,
			wantEntID:   "b-1",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/skills/searchHint":
					writeJSON(t, w, `{"code":20000,"msg":"成功","data":`+testCase.candidates+`,"success":true}`)
				case "/skills/dataDimension":
					writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":{"entName":"深圳市腾讯计算机系统有限公司","entid":"resolved"},"totalCount":0},"success":true}`)
				default:
					t.Errorf("意外路径 %s", r.URL.Path)
				}
			}))
			defer server.Close()

			dimension, _ := ParseDimension("B1")
			result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Query(context.Background(), QueryRequest{Keyword: testCase.keyword, Dimension: dimension})
			if err != nil {
				t.Fatalf("查询不应失败: %v", err)
			}
			if result.Outcome != testCase.wantOutcome {
				t.Fatalf("判定应为 %s，实际 %s", testCase.wantOutcome, result.Outcome)
			}
			if len(result.Candidates) != testCase.wantCandidLen {
				t.Errorf("候选数应为 %d，实际 %d", testCase.wantCandidLen, len(result.Candidates))
			}
			if testCase.wantOutcome == OutcomeAmbiguous {
				if len(result.Records) != 0 {
					t.Errorf("没确定主体时不该带记录，实际 %d 条", len(result.Records))
				}
				return
			}
			if result.EntID != testCase.wantEntID {
				t.Errorf("主体应为 %s，实际 %s", testCase.wantEntID, result.EntID)
			}
		})
	}
}

func TestQueryWithEntIDSkipsSearch(t *testing.T) {
	var searchCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/skills/searchHint" {
			searchCalls++
		}
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[{"shaName":"深圳市腾讯企业管理有限公司","fundedRatio":"100%"}],"totalCount":1},"success":true}`)
	}))
	defer server.Close()

	dimension, _ := ParseDimension("B2")
	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Query(context.Background(), QueryRequest{
		EntID: "757HLcSHedY", Dimension: dimension,
	})
	if err != nil {
		t.Fatalf("查询不应失败: %v", err)
	}
	if searchCalls != 0 {
		t.Errorf("给了 entid 就不该再搜主体，实际 %d 次", searchCalls)
	}
	if result.Outcome != OutcomeOK || result.RecordCount != 1 {
		t.Errorf("应返回一条股东记录，实际 %s/%d", result.Outcome, result.RecordCount)
	}
	if result.DimensionLabel != "企业股东信息" {
		t.Errorf("维度名应为中文标签，实际 %q", result.DimensionLabel)
	}
}

func TestQueryNoMatchReturnsCandidatesFieldOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":[],"success":true}`)
	}))
	defer server.Close()

	dimension, _ := ParseDimension("B1")
	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Query(context.Background(), QueryRequest{Keyword: "不存在", Dimension: dimension})
	if err != nil {
		t.Fatalf("没有匹配不是失败: %v", err)
	}
	if result.Outcome != OutcomeNoMatch {
		t.Errorf("判定应为 no_match，实际 %s", result.Outcome)
	}
	if result.EntID != "" || len(result.Records) != 0 {
		t.Errorf("没匹配到主体时不该有主体与记录: %+v", result)
	}
}

func TestParseDimensionAcceptsThreeSpellings(t *testing.T) {
	for _, raw := range []string{"B1", "b1", " biz_basic_info ", "企业基本信息"} {
		dimension, err := ParseDimension(raw)
		if err != nil {
			t.Fatalf("%q 应能解析: %v", raw, err)
		}
		if dimension.Version != "B1" {
			t.Errorf("%q 应解析成 B1，实际 %s", raw, dimension.Version)
		}
	}
	if _, err := ParseDimension("Z9"); err == nil {
		t.Error("未知维度应在本地就被拒绝")
	}
	var invalid *InvalidInputError
	if _, err := ParseDimension("Z9"); !errors.As(err, &invalid) {
		t.Error("未知维度属于参数错误")
	}
}

func TestNotConfiguredIsItsOwnError(t *testing.T) {
	cases := []struct {
		name   string
		client *Client
	}{
		{name: "未启用", client: NewClient(Config{Enabled: false, BaseURL: "http://example.invalid", Keys: []Key{key("k", "s")}})},
		{name: "没有 Key", client: NewClient(Config{Enabled: true, BaseURL: "http://example.invalid"})},
		{name: "空 Key 槽位不算凭据", client: NewClient(Config{Enabled: true, BaseURL: "http://example.invalid", Keys: []Key{{ID: "k", APIKey: "  "}}})},
		{name: "空客户端", client: NewClient(Config{})},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.client.IsEnabled() {
				t.Fatal("未配置时 IsEnabled 应为 false")
			}
			if _, err := testCase.client.Search(context.Background(), "腾讯"); !errors.Is(err, ErrNotConfigured) {
				t.Errorf("应返回 ErrNotConfigured，实际 %v", err)
			}
		})
	}
}

func TestStatusNeverLeaksKeyMaterial(t *testing.T) {
	client := NewClient(Config{Enabled: true, BaseURL: "https://m.riskbird.com/prod-qbb-api", Keys: []Key{key("fengniao#0", "super-secret-value")}})
	component := client.Status()
	if component.State != "unverified" {
		t.Errorf("配好但未探测时状态应为 unverified，实际 %s", component.State)
	}
	if strings.Contains(component.Detail, "super-secret-value") {
		t.Errorf("健康详情不应包含凭据: %s", component.Detail)
	}
	if !strings.Contains(component.Detail, "1 key slot") {
		t.Errorf("健康详情应说明槽位数量: %s", component.Detail)
	}
	disabled := NewClient(Config{}).Status()
	if disabled.State != "disabled" {
		t.Errorf("未启用时状态应为 disabled，实际 %s", disabled.State)
	}
}

func TestDecodeRecordsHandlesScalarPayload(t *testing.T) {
	if _, err := decodeRecords(json.RawMessage(`"just a string"`)); err == nil {
		t.Error("形状不认识时应报错，而不是悄悄当成没有记录")
	}
}

// TestFetchReadsSeriousIllegalPath 覆盖 D2 的结构差异：严重违法的记录在
// data.SERILLEGAL 里，不在 data.apiData。
func TestFetchReadsSeriousIllegalPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("version"); got != "D2" {
			t.Errorf("维度应以 version 参数发出，实际 %q", got)
		}
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"totalCount":1,"SERILLEGAL":[{"entname":"某某公司","inreason":"被列入严重违法失信名单","indate":"2024-05-06","inorg":"某市场监督管理局"}]},"success":true}`)
	}))
	defer server.Close()

	dimension, err := ParseDimension("严重违法")
	if err != nil {
		t.Fatalf("严重违法应能解析: %v", err)
	}
	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Fetch(context.Background(), "abc", dimension)
	if err != nil {
		t.Fatalf("取值不应失败: %v", err)
	}
	if result.RecordCount != 1 || result.Outcome != OutcomeOK {
		t.Fatalf("SERILLEGAL 里的记录应被采到: %+v", result)
	}
	if result.Records[0]["inreason"] != "被列入严重违法失信名单" {
		t.Errorf("上游字段名应原样保留，实际 %v", result.Records[0])
	}
	if result.RecordsTruncated {
		t.Errorf("1 条记录对 1 条总数不该标成截断: %+v", result)
	}
}

// TestNoDataCodeIsAnEmptyAnswer 说明 3000000 是"上游说没找到"，不是故障：它既不能
// 让搜索变成报错，也不能让维度查询变成报错。
func TestNoDataCodeIsAnEmptyAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":3000000,"msg":"暂时没有找到相关数据","data":null,"success":false}`)
	}))
	defer server.Close()
	client := newTestClient(t, server, key("fengniao#0", "secret-1"))

	search, err := client.Search(context.Background(), "不存在的企业")
	if err != nil {
		t.Fatalf("没有数据不是错误: %v", err)
	}
	if search.Outcome != OutcomeNoMatch || len(search.Candidates) != 0 {
		t.Errorf("3000000 应判成 no_match，实际 %+v", search)
	}

	dimension, _ := ParseDimension("B2")
	result, err := client.Fetch(context.Background(), "abc", dimension)
	if err != nil {
		t.Fatalf("没有数据不是错误: %v", err)
	}
	if result.Outcome != OutcomeEmpty || result.RecordCount != 0 {
		t.Errorf("3000000 应判成 empty，实际 %+v", result)
	}
}

// TestRecordsTruncatedWhenUpstreamHasMore 说明上游一个维度单次最多回 5 条：总数比
// 记录数大就要标出来，否则调用方会把"前 5 条"当成全部。
func TestRecordsTruncatedWhenUpstreamHasMore(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[{"shaName":"甲"},{"shaName":"乙"}],"totalCount":140},"success":true}`)
	}))
	defer server.Close()

	dimension, _ := ParseDimension("B2")
	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Fetch(context.Background(), "abc", dimension)
	if err != nil {
		t.Fatalf("取值不应失败: %v", err)
	}
	if !result.RecordsTruncated {
		t.Errorf("总数 140、记录 2 条时应标出截断: %+v", result)
	}
}

// TestSearchParsesMatchType 说明搜索要带上游的命中字段：命中的是股东而不是企业名，
// 对"这到底是不是这家公司"的判断完全不同。带高亮标签的 ENTNAME_SEARCH 不参与解析。
func TestSearchParsesMatchType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":[`+
			`{"entid":"ent-1","ENTNAME":"小米科技有限责任公司","highlightNameType":"公司名称","ENTNAME_SEARCH":"<span>小米</span>科技有限责任公司"},`+
			`{"entid":"ent-2","entName":"某投资有限公司","highlightNameType":"股东"}`+
			`],"success":true}`)
	}))
	defer server.Close()

	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).Search(context.Background(), "小米")
	if err != nil {
		t.Fatalf("搜索不应失败: %v", err)
	}
	if len(result.Candidates) != 2 {
		t.Fatalf("应有 2 个候选: %+v", result.Candidates)
	}
	if result.Candidates[0].Name != "小米科技有限责任公司" || result.Candidates[0].MatchType != "公司名称" {
		t.Errorf("ENTNAME 应作为名称回退并带上命中字段: %+v", result.Candidates[0])
	}
	if strings.Contains(result.Candidates[0].Name, "<span>") {
		t.Errorf("带高亮标签的名称不能进结果: %q", result.Candidates[0].Name)
	}
	if result.Candidates[1].MatchType != "股东" {
		t.Errorf("命中字段应原样带回: %+v", result.Candidates[1])
	}
}

// TestParseDimensionAcceptsAliases 说明维度参数直接吃上游工具关键词表里的说法。
func TestParseDimensionAcceptsAliases(t *testing.T) {
	cases := map[string]string{
		"股东":   "B2",
		"股权结构": "B2",
		"董监高":  "B3",
		"被投企业": "B4",
		"工商变更": "B5",
		"老赖":   "C3",
		"限高":   "C4",
		"经营异常": "D1",
		"黑名单":  "D2",
		"罚款":   "D11",
		"查法人":  "B1",
	}
	for raw, want := range cases {
		dimension, err := ParseDimension(raw)
		if err != nil {
			t.Errorf("%q 应能解析: %v", raw, err)
			continue
		}
		if dimension.Version != want {
			t.Errorf("%q 应解析成 %s，实际 %s", raw, want, dimension.Version)
		}
	}
}

// TestParseProfileCoversDueDiligenceDimensions 说明尽调方案是上游指南的顺序：先工商
// （B1–B5），再经营风险（D1/D2/D11），最后法律诉讼（C2/C3/C4）。
func TestParseProfileCoversDueDiligenceDimensions(t *testing.T) {
	profile, ok := ParseProfile("企业尽调")
	if !ok {
		t.Fatalf("尽调应能解析成方案")
	}
	var versions []string
	for _, dimension := range profile.Dimensions {
		versions = append(versions, dimension.Version)
	}
	want := "B1 B2 B3 B4 B5 D1 D2 D11 C2 C3 C4"
	if got := strings.Join(versions, " "); got != want {
		t.Errorf("尽调维度顺序应为 %q，实际 %q", want, got)
	}
	if _, ok := ParseProfile("B1"); ok {
		t.Error("具体维度不该被当成方案")
	}
}

// TestQueryProfileResolvesSubjectOnceAndKeepsGoing 说明方案查询的两条行为：主体只解析
// 一次，以及单个维度失败不丢其它维度的结果。
func TestQueryProfileResolvesSubjectOnceAndKeepsGoing(t *testing.T) {
	searches := 0
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/skills/searchHint" {
			searches++
			writeJSON(t, w, searchOKBody)
			return
		}
		version := r.URL.Query().Get("version")
		requested = append(requested, version)
		if version == "D2" {
			writeJSON(t, w, `{"code":500,"msg":"boom","data":null,"success":false}`)
			return
		}
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[{"entName":"腾讯云计算（北京）有限责任公司"}],"totalCount":1},"success":true}`)
	}))
	defer server.Close()

	profile, _ := ParseProfile("尽调")
	result, err := newTestClient(t, server, key("fengniao#0", "secret-1")).QueryProfile(context.Background(), ProfileRequest{
		Keyword: "腾讯云计算（北京）有限责任公司",
		Profile: profile,
	})
	if err != nil {
		t.Fatalf("方案查询不应失败: %v", err)
	}
	if searches != 1 {
		t.Errorf("主体只该解析一次，实际 %d 次", searches)
	}
	if len(requested) != len(profile.Dimensions) {
		t.Errorf("应当问完方案里的每个维度，实际 %v", requested)
	}
	if len(result.Dimensions) != len(profile.Dimensions)-1 {
		t.Errorf("失败的维度之外都该有结果，实际 %d 个", len(result.Dimensions))
	}
	if len(result.Failures) != 1 || result.Failures[0].Dimension != "D2" {
		t.Errorf("失败的维度应逐条记账: %+v", result.Failures)
	}
	if result.Outcome != OutcomeOK || result.Group != "profile" {
		t.Errorf("方案结果应判成 ok 并标出 group=profile: %+v", result)
	}
	if result.EntID != "757HLcSHedY" || result.CompanyName != "腾讯云计算（北京）有限责任公司" {
		t.Errorf("主体应由完全同名的候选定下来: %+v", result)
	}
}

// TestQueryProfileStopsWhenCredentialIsRejected 说明凭据或额度问题不在方案里逐个维度
// 重试：同一笔账再问十遍还是失败，所以一个维度都没成功时直接报错。
func TestQueryProfileStopsWhenCredentialIsRejected(t *testing.T) {
	dimensionCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/skills/searchHint" {
			writeJSON(t, w, searchOKBody)
			return
		}
		dimensionCalls++
		writeJSON(t, w, `{"code":9999,"msg":"访问已达上限","data":null,"success":false}`)
	}))
	defer server.Close()

	profile, _ := ParseProfile("尽调")
	_, err := newTestClient(t, server, key("fengniao#0", "secret-1")).QueryProfile(context.Background(), ProfileRequest{
		Keyword: "腾讯云计算（北京）有限责任公司",
		Profile: profile,
	})
	if err == nil {
		t.Fatal("额度耗尽应当报错")
	}
	if OutcomeOf(err) != OutcomeQuotaExhausted {
		t.Errorf("应当保留额度耗尽的判定，实际 %v", err)
	}
	if dimensionCalls != 1 {
		t.Errorf("额度耗尽后不该继续问其它维度，实际问了 %d 个", dimensionCalls)
	}
}
