package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestShodanSearchReadsHTTPStatusCode 是对照 v1 适配器
// （internal/adapter/shodan.go:382，读 m.HTTP["status_code"]）后补的回归测试。
//
// 2026-10-13 对照时发现 v2 把这个键写成了 `status`——Shodan 不发这个键，于是
// 每条 Shodan 资产的状态码恒为 0，而且不报错。v1 那边对整个 http 对象用
// map[string]interface{} 并特意注释"keeps every sub-key instead of failing to
// decode numeric values (e.g. status_code) into string fields"，防的正是这类
// 键名与类型想当然。
func TestShodanSearchReadsHTTPStatusCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "total": 1,
		  "matches": [
		    {"ip_str":"203.0.113.10","port":443,"transport":"tcp",
		     "hostnames":["a.example.com"],"domains":["a.example.com"],
		     "http":{"title":"Alpha","server":"nginx","status_code":200,
		              "headers":{"Server":"nginx","Set-Cookie":["a=1","b=2"]}},
		     "ssl":{"cert":{"subject":{"CN":"a.example.com"}}}}
		  ]
		}`))
	}))
	defer server.Close()

	adapter := NewShodanAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), "hostname:a.example.com", SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("got %d assets, want 1", len(result.Assets))
	}

	asset := result.Assets[0]
	if asset.StatusCode != 200 {
		t.Errorf("StatusCode = %d, want 200 from http.status_code", asset.StatusCode)
	}
	if asset.Title != "Alpha" {
		t.Errorf("Title = %q, want the http title", asset.Title)
	}
	if asset.Server != "nginx" {
		t.Errorf("Server = %q, want the http server", asset.Server)
	}
	// Set-Cookie 是数组形状：写死 map[string]string 会让整条响应解析失败。
	if !strings.Contains(asset.Header, "Set-Cookie: a=1, b=2") {
		t.Errorf("Header = %q, want the repeated Set-Cookie joined", asset.Header)
	}
}

// TestShodanHeaderValuesAcceptsBothShapes 钉住单字符串与字符串数组两种形状都读得
// 出来。这是同一个坑的两半：只处理一种，另一种就让整次搜索失败。
func TestShodanHeaderValuesAcceptsBothShapes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"单个字符串", `"nginx"`, "nginx"},
		{"字符串数组", `["a=1","b=2"]`, "a=1, b=2"},
		{"空数组", `[]`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := shodanHeaderValues([]byte(c.raw))
			if got != c.want {
				t.Errorf("shodanHeaderValues(%s) = %q, want %q", c.raw, got, c.want)
			}
		})
	}
}

// TestShodanSearchPromotesNestedFingerprintsAndKeepsUndeclaredFieldsFlat 守住
// 指纹能到关联阶段。Shodan 的能力表把 http.favicon.hash 与 ssl.cert.fingerprint
// 列为可查字段（shodan.go:68），而原来的 match 是 Search 里的匿名结构——
// 匿名结构挂不了 UnmarshalJSON，上游发来的键整个被 encoding/json 丢掉。
//
// 探针实测（2026-10-13）：加 Extra 之前，Extra 只有 country/region/city/asn/
// org/isp/os/product/version/hostnames 十个键，两个指纹都不在。
func TestShodanSearchPromotesNestedFingerprintsAndKeepsUndeclaredFieldsFlat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "total": 1,
		  "matches": [
		    {"ip_str":"203.0.113.10","port":443,"transport":"tcp",
		     "hostnames":["example.com"],"domain":"example.com",
		     "country_code":"CN","region_code":"BJ","city":"BJ",
		     "asn":"AS1","org":"O","isp":"I","os":"linux","product":"nginx","version":"1",
		     "http":{"title":"T","server":"nginx","status_code":200,
		             "favicon":{"hash":-1234,"location":"https://example.com/favicon.ico"}},
		     "ssl":{"cert":{"fingerprint_sha256":"shodan-cert-value","subject":{"cn":"example.com"}}},
		     "vulns":{"CVE-2021-44228":{}},
		     "tags":["cloud","cdn"]}
		  ]
		}`))
	}))
	defer server.Close()

	adapter := NewShodanAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `org:"Example"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("资产数 = %d, want 1", len(result.Assets))
	}
	extra := result.Assets[0].Extra

	// http.favicon.hash 与 ssl.cert.fingerprint 都在嵌套层，必须显式提成扁平键。
	if extra["favicon"] != "-1234" {
		t.Errorf("Extra[favicon] = %#v, want -1234（从 http.favicon.hash 提升）", extra["favicon"])
	}
	if extra["cert"] != "shodan-cert-value" {
		t.Errorf("Extra[cert] = %#v, want shodan-cert-value（从 ssl.cert.fingerprint 提升）", extra["cert"])
	}
	// 嵌套的 ssl 原样保留，供人工核对；提升不等于替换。
	if _, ok := extra["ssl"]; !ok {
		t.Error("Extra[ssl] 没了：提升 cert 时不能把原始嵌套结构丢掉")
	}
	// 但形态要和 ZoomEye 那边一致：同一个 ssl 键在 ZoomEye 是解出来的 map，在
	// Shodan 是 json.RawMessage 的话，下游读 Extra 就得按引擎分支处理，而 Extra
	// 本来就是给下游统一读的。
	ssl, ok := extra["ssl"].(map[string]interface{})
	if !ok {
		t.Fatalf("Extra[ssl] 的类型 = %T, want map[string]interface{}（与 ZoomEye 同形态）", extra["ssl"])
	}
	cert, ok := ssl["cert"].(map[string]interface{})
	if !ok {
		t.Fatalf("Extra[ssl][cert] 的类型 = %T, want map[string]interface{}", ssl["cert"])
	}
	if cert["fingerprint_sha256"] != "shodan-cert-value" {
		t.Errorf("Extra[ssl][cert][fingerprint_sha256] = %#v, want shodan-cert-value", cert["fingerprint_sha256"])
	}
	// 结构体没声明的新字段（vulns / tags）同样要扁平可见。
	if _, ok := extra["vulns"]; !ok {
		t.Error("Extra[vulns] 没了：上游没声明的键不应被静默丢掉")
	}
	if _, ok := extra["tags"]; !ok {
		t.Error("Extra[tags] 没了：上游没声明的键不应被静默丢掉")
	}

	// 已知字段不能被上游同名的未声明键盖掉。
	if extra["org"] != "O" {
		t.Errorf("Extra[org] = %#v, want O", extra["org"])
	}
	if extra["country"] != "CN" {
		t.Errorf("Extra[country] = %#v, want CN", extra["country"])
	}
}

func TestShodanRejectsHTML200ResponseInsteadOfEmptySuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>WAF block page</body></html>"))
	}))
	defer server.Close()

	adapter := NewShodanAdapter("key")
	adapter.baseURL = server.URL
	if err := adapter.Authenticate(context.Background()); err == nil {
		t.Fatal("expected Authenticate on HTML 200 to fail")
	}
	if _, err := adapter.GetQuota(context.Background()); err == nil {
		t.Fatal("expected GetQuota on HTML 200 to fail")
	}
	adapter.authed = true
	if _, err := adapter.Search(context.Background(), "port:80", SearchOptions{}); err == nil {
		t.Fatal("expected Search on HTML 200 to fail")
	}
}
