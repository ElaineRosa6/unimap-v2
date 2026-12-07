package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHunterSearchUsesCurrentCredentialParameterAndFlexibleQuotaFields(t *testing.T) {
	const apiKey = "test-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("path = %q, want /search", r.URL.Path)
		}
		if got := r.URL.Query().Get("api-key"); got != apiKey {
			t.Errorf("api-key = %q, want test key", got)
		}
		if r.URL.Query().Get("api_key") != "" {
			t.Error("legacy api_key parameter is present")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"total":0,"arr":[],"consume_quota":"0","rest_quota":"99"}}`))
	}))
	defer server.Close()

	adapter := NewHunterAdapter(apiKey)
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || !result.Pagination.UpstreamTotalKnown || result.Pagination.UpstreamTotal != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

// TestHunterSearchReadsTheFieldNamesHunterActuallySends 是对照 v1 适配器
// （internal/adapter/hunter.go:36-56）与 v1 抓包解析器
// （internal/screenshot/network_collector.go:339）后补的回归测试。
//
// 2026-10-13 对照时发现 v2 把标题读成 `title`，而 Hunter 发的是 `web_title`
// ——每条 Hunter 资产的标题都是空的，而且不报错，因为 JSON 里没有 `title` 键时
// 静默留空。同一处还漏了 header_server / status_code / isp / as_org 四个字段，
// 而 model.Asset 有 Server 与 StatusCode 两个位子一直空着。
//
// port 同时喂数字与字符串两种形状：v1 那边是 float64 并注释"float64 in JSON"，
// 但同一个字段在不同部署上两种都出现过，写死 int 会让另一种形状的整条响应
// 解析失败——那是一次"搜索失败"，不是"没有资产"。
func TestHunterSearchReadsTheFieldNamesHunterActuallySends(t *testing.T) {
	const apiKey = "test-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "code": 200,
		  "message": "success",
		  "data": {
		    "total": 2,
		    "arr": [
		      {"url":"https://a.example.com/","ip":"203.0.113.10","port":443,"protocol":"https",
		       "web_title":"Alpha Panel","header_server":"nginx","status_code":200,
		       "domain":"a.example.com","country":"中国","province":"北京","city":"北京",
		       "isp":"示例联通","as_org":"示例科技","banner":"HTTP/1.1 200 OK",
		       "company":"示例公司","updated_at":"2026-10-01 10:00:00"},
		      {"url":"http://b.example.com/","ip":"203.0.113.11","port":"8080","protocol":"http",
		       "web_title":"Beta Panel","header_server":"Apache","status_code":"301",
		       "domain":"b.example.com","isp":"示例电信","as_org":"示例网络"}
		    ]
		  }
		}`))
	}))
	defer server.Close()

	adapter := NewHunterAdapterWithBaseURL(apiKey, server.URL)
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 2 {
		t.Fatalf("got %d assets, want 2", len(result.Assets))
	}

	numeric := result.Assets[0]
	if numeric.Title != "Alpha Panel" {
		t.Errorf("Title = %q, want the web_title field", numeric.Title)
	}
	if numeric.Server != "nginx" {
		t.Errorf("Server = %q, want header_server", numeric.Server)
	}
	if numeric.StatusCode != 200 {
		t.Errorf("StatusCode = %d, want 200 from status_code", numeric.StatusCode)
	}
	if numeric.Port != 443 {
		t.Errorf("Port = %d, want 443 from a JSON number", numeric.Port)
	}
	if numeric.Host != "a.example.com" {
		t.Errorf("Host = %q, want the domain", numeric.Host)
	}
	if got := numeric.Extra["isp"]; got != "示例联通" {
		t.Errorf("Extra[isp] = %v, want the isp field", got)
	}
	if got := numeric.Extra["as_org"]; got != "示例科技" {
		t.Errorf("Extra[as_org] = %v, want as_org", got)
	}

	// 第二条把 port 与 status_code 写成字符串：同样要解析出来，不能整条响应失败。
	quoted := result.Assets[1]
	if quoted.Port != 8080 {
		t.Errorf("Port = %d, want 8080 from a JSON string", quoted.Port)
	}
	if quoted.StatusCode != 301 {
		t.Errorf("StatusCode = %d, want 301 from a JSON string", quoted.StatusCode)
	}
	if quoted.Title != "Beta Panel" {
		t.Errorf("Title = %q, want the web_title field", quoted.Title)
	}
}

// TestHunterSearchUsesConfiguredBaseURL 守住 engines.hunter.base_url 这条读取
// 路径。config/defaults.go 给这个键设了默认值、config/validation.go 还要求它
// 非空，而适配器原来把地址写死在代码里——配置层三件套齐全，旋钮是假的。
func TestHunterSearchUsesConfiguredBaseURL(t *testing.T) {
	var gotHost, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"total":0,"arr":[]}}`))
	}))
	defer server.Close()

	adapter := NewHunterAdapterWithBaseURL("test-secret", server.URL+"/")
	if _, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1}); err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if gotPath != "/search" {
		t.Errorf("path = %q, want /search on the configured base URL", gotPath)
	}
	if gotHost == "" {
		t.Error("request never reached the configured base URL")
	}

	// 留空时仍然用内置官方地址，不能变成空串。
	fallback := NewHunterAdapterWithBaseURL("test-secret", "")
	if fallback.baseURL != "https://hunter.qianxin.com/openApi" {
		t.Errorf("baseURL = %q, want the built-in official address when unset", fallback.baseURL)
	}
}

// TestHunterSearchKeepsUndeclaredFieldsFlatInExtra 守住所声明字段之外的键不再
// 被静默丢掉。Hunter 的能力表把 cert 列为可查字段（hunter.go:85），上游响应里
// 也有它，而 hunterRecord 不声明时 encoding/json 直接把它扔掉——
// correlationFingerprints 正是从 asset.Extra 里按 cert 键名取指纹的，丢了它就
// 等于 same_certificate 这种关联永远不触发。
//
// 探针实测（2026-10-13）：加 UnmarshalJSON 之前，Extra 只有 country/province/
// city/domain/company/component/updated_at/isp/as_org 九个键，cert 不在其中。
func TestHunterSearchKeepsUndeclaredFieldsFlatInExtra(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"message":"success","data":{"total":1,"arr":[{
			"ip":"1.1.1.1","port":80,"domain":"example.com","web_title":"T",
			"country":"CN","province":"BJ","city":"BJ","isp":"I","as_org":"O",
			"company":"X","component":"C","updated_at":"2026-01-01",
			"cert":"hunter-cert-value","icon_hash":"hunter-icon-value",
			"upstream_new_field":"nested-value"
		}]}}`))
	}))
	defer server.Close()

	adapter := NewHunterAdapterWithBaseURL("test-key", server.URL)
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("资产数 = %d, want 1", len(result.Assets))
	}
	extra := result.Assets[0].Extra

	// cert 与 icon_hash 都是能力表声明过的查询字段，扁平落到 Extra 才能被
	// correlationFingerprints 取到。
	if extra["cert"] != "hunter-cert-value" {
		t.Errorf("Extra[cert] = %#v, want hunter-cert-value", extra["cert"])
	}
	if extra["icon_hash"] != "hunter-icon-value" {
		t.Errorf("Extra[icon_hash] = %#v, want hunter-icon-value", extra["icon_hash"])
	}
	// 结构体没声明、以后可能加的新字段同样要扁平可见，不能只在嵌套里。
	if extra["upstream_new_field"] != "nested-value" {
		t.Errorf("Extra[upstream_new_field] = %#v, want nested-value", extra["upstream_new_field"])
	}

	// 已知字段不能被上游同名的未声明键盖掉。
	if extra["country"] != "CN" {
		t.Errorf("Extra[country] = %#v, want CN", extra["country"])
	}
	if extra["isp"] != "I" {
		t.Errorf("Extra[isp] = %#v, want I", extra["isp"])
	}
}

func TestHunterComponentUnmarshalShapes(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantLen int
	}{
		{name: "string", raw: `"nginx"`, want: "nginx", wantLen: 1},
		{name: "string_array", raw: `["nginx","php"]`, want: "nginx,php", wantLen: 2},
		{name: "object_array", raw: `[{"name":"nginx","version":"1.18.0"},{"name":"php"}]`, want: "nginx/1.18.0,php", wantLen: 2},
		{name: "null", raw: `null`, want: "", wantLen: 0},
		{name: "empty_array", raw: `[]`, want: "", wantLen: 0},
		{name: "unexpected_number", raw: `123`, want: "", wantLen: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var c hunterComponent
			if err := json.Unmarshal([]byte(tc.raw), &c); err != nil {
				t.Fatalf("Unmarshal(%s) error = %v", tc.raw, err)
			}
			if got := c.String(); got != tc.want {
				t.Errorf("String() = %q, want %q", got, tc.want)
			}
			if len(c) != tc.wantLen {
				t.Errorf("len = %d, want %d", len(c), tc.wantLen)
			}
		})
	}
}
