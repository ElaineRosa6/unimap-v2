package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestZoomEyeSearchUsesV2Endpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/search" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s, want POST /v2/search", r.Method, r.URL.Path)
		}
		if r.Header.Get("API-KEY") != "test-key" {
			t.Error("API-KEY header missing")
		}
		var body struct {
			QBase64 string `json:"qbase64"`
			Page    int    `json:"page"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.QBase64 == "" || body.Page != 1 {
			t.Errorf("unexpected request body: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":60000,"total":1,"data":[{"ip":"203.0.113.1","port":"443","service":"https","title":"test"}]}`))
	}))
	defer server.Close()

	adapter := NewZoomEyeAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `ip:"203.0.113.1"`, SearchOptions{Page: 1, PageSize: 1, MaxAssets: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || !result.Pagination.UpstreamTotalKnown || result.Pagination.UpstreamTotal != 1 || len(result.Assets) != 1 || result.Assets[0].Port != 443 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

// ZoomEye 的 Notes 里原来写"v2 已弃用 v1 的 field:\"value\" 冒号写法"。在
// unimap v2 的文档里这句话只能被读成自家版本史，而它是错的：v1 那条注释
// （zoomeye.go:190「字段映射 — v2 API 语法: field=\"value\" (非 v1 的
// +field:\"value\")」）说的是 **ZoomEye 自己的两个 API 版本**。这条测试把话说清：
// 提版本时必须点明是 ZoomEye 的接口，不能让 agent 以为 unimap 改过语法。
func TestZoomEyeSyntaxNotesAttributeTheAPIVersionToZoomEye(t *testing.T) {
	notes := NewZoomEyeAdapter("test-key").Capabilities().QuerySyntax.Notes

	if strings.Contains(notes, "v2 已弃用") || strings.Contains(notes, "已弃用 v1") {
		t.Errorf("Notes 不能把 ZoomEye 的接口版本史说成 unimap 的：%s", notes)
	}
	if !strings.Contains(notes, "ZoomEye") {
		t.Errorf("Notes 要说清换写法的是 ZoomEye 自己的 API：%s", notes)
	}
	if !strings.Contains(notes, "field=\"value\"") {
		t.Errorf("Notes 要给出当前正确的写法：%s", notes)
	}
}

// TestZoomEyeSearchPromotesNestedCertAndKeepsUndeclaredFieldsFlat 守住指纹能到
// 关联阶段。ZoomEye 的能力表把 iconhash 与 ssl.cert.fingerprint 列为可查字段
// （zoomeye.go:97），而 zoomEyeV2Item 两者都没声明——iconhash 是顶层标量，
// ssl 是嵌套对象，闭结构体下 encoding/json 把两个都静默丢掉。
//
// 探针实测（2026-10-13）：加 UnmarshalJSON 之前，Extra 只有 domain/country/
// province/city/org/isp/last_seen 七个键。
func TestZoomEyeSearchPromotesNestedCertAndKeepsUndeclaredFieldsFlat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":60000,"message":"","total":1,"data":[{
			"ip":"1.1.1.1","port":80,"domain":"example.com","hostname":"example.com",
			"title":"T","server":"nginx","country":"CN",
			"org":"O","isp":"I","last_seen":"2026-01-01",
			"iconhash":"zoomeye-icon-value",
			"ssl":{"cert":{"fingerprint":"zoomeye-cert-value","subject":{"cn":"example.com"}}},
			"upstream_new_field":"nested-value"
		}]}`))
	}))
	defer server.Close()

	adapter := NewZoomEyeAdapter("test-key")
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `domain="example.com"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("资产数 = %d, want 1", len(result.Assets))
	}
	extra := result.Assets[0].Extra

	// iconhash 是顶层标量，扁平落到 Extra 就能被 correlationFingerprints 取到。
	if extra["iconhash"] != "zoomeye-icon-value" {
		t.Errorf("Extra[iconhash] = %#v, want zoomeye-icon-value", extra["iconhash"])
	}
	// ssl.cert.fingerprint 在嵌套对象里，必须显式提成扁平 cert。
	if extra["cert"] != "zoomeye-cert-value" {
		t.Errorf("Extra[cert] = %#v, want zoomeye-cert-value（从 ssl.cert.fingerprint 提升）", extra["cert"])
	}
	// 嵌套的 ssl 原样保留，供人工核对；提升不等于替换。
	if _, ok := extra["ssl"]; !ok {
		t.Error("Extra[ssl] 没了：提升 cert 时不能把原始嵌套结构丢掉")
	}
	// 结构体没声明的新字段同样要扁平可见。
	if extra["upstream_new_field"] != "nested-value" {
		t.Errorf("Extra[upstream_new_field] = %#v, want nested-value", extra["upstream_new_field"])
	}

	// 已知字段不能被上游同名的未声明键盖掉。
	if extra["domain"] != "example.com" {
		t.Errorf("Extra[domain] = %#v, want example.com", extra["domain"])
	}
	if extra["org"] != "O" {
		t.Errorf("Extra[org] = %#v, want O", extra["org"])
	}
}

func TestZoomEyeRejectsHTML200ResponseInsteadOfZeroCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>proxy challenge</body></html>"))
	}))
	defer server.Close()

	adapter := NewZoomEyeAdapter("key")
	adapter.baseURL = server.URL
	adapter.authed = true
	if _, err := adapter.Search(context.Background(), "port=80", SearchOptions{}); err == nil {
		t.Fatal("expected ZoomEye Search on HTML 200 to fail")
	}
}
