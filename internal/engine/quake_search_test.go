package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 请求体必须和 v1 的 quakeSearchRequest 一致：只有 query / start / size，
// **不发 include**。
//
// 这里曾经发一份 include 白名单。它按「可筛选字段」校验，传了不认识的字段整条
// 请求以 code q2001 失败（当时带着 "location"，于是每一次 Quake 搜索都必然
// 失败）。但把非法字段删掉之后白名单留了下来，而它是个过滤器：上游只返回点过
// 名的字段，domain / url / location.* / service.http.status_code 这些 v1 能拿到
// 的字段被我们自己挡在门外，且不报错。把这些字段补进 include 不是出路——实测
// 的合法集合里本来就没有它们（location 就是因为不在集合里才触发 q2001 的），
// 补进去等于把 100% 失败改回来。
func TestQuakeSearchRequestMatchesV1Shape(t *testing.T) {
	var body map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = map[string]json.RawMessage{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":[],"meta":{"pagination":{"total":0}}}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL + "/api"
	if _, err := adapter.Search(context.Background(), `app:"Apache"`, SearchOptions{Page: 3, PageSize: 20}); err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	for _, key := range []string{"query", "start", "size"} {
		if _, ok := body[key]; !ok {
			t.Errorf("请求体少了 %q：%v", key, body)
		}
	}
	if _, ok := body["include"]; ok {
		t.Errorf("请求体不该带 include：它是个过滤器，会把 v1 能拿到的字段挡在门外：%v", body)
	}
	if got := string(body["start"]); got != "40" {
		t.Errorf("start = %s, want 40（第 3 页、每页 20）", got)
	}
	if got := string(body["size"]); got != "20" {
		t.Errorf("size = %s, want 20", got)
	}
}

// 上游报错时 data 是 {}（对象，不是数组）。边收边解析会让 resty 抛一个 Go 的
// unmarshal 报错，把上游真正的说明整个盖掉——调用方看到的是我们的解析 bug，
// 而不是它该改的那个字段。这条测试用 2026-10-12 抓到的真实错误报文。
func TestQuakeSearchSurfacesTheUpstreamMessageWhenDataIsAnObject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"q2001","message":"筛选字段传参错误: ['location'], 请调用可筛选字段接口查看可筛选字段","data":{},"meta":{}}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL + "/api"
	_, err := adapter.Search(context.Background(), `app:"Apache"`, SearchOptions{Page: 1, PageSize: 1})
	if err == nil {
		t.Fatal("上游报错时 Search 必须失败")
	}
	if !strings.Contains(err.Error(), "筛选字段传参错误") {
		t.Errorf("错误里要带上游的原文，实际是：%v", err)
	}
	if strings.Contains(err.Error(), "cannot unmarshal") {
		t.Errorf("错误不该是我们的解析报错，那会把上游的说明盖掉：%v", err)
	}
}

// 这条用的报文是 2026-10-12 从真实上游抓回来的，一个字节都没改。它钉住：
// 协议取 service.name 而不是 transport（v1 的做法，"http/ssl" 比 "tcp" 信息量
// 大）、数字形态的 asn / org 原样进 extra、资产 ID 用上游的 id（带传输协议，
// 同端口 tcp 与 quic 不会并成一条）。
func TestQuakeSearchParsesTheRealResponseShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"Successful.","data":[{"hostname":"digital7.de","org":"Host Europe GmbH","port":443,"service":{"name":"http/ssl","http":{"server":"Apache","host":"www.schrauben-direkt.com","title":"\n   Schrauben kaufen im Shop von Schrauben Direkt\n  "}},"ip":"178.77.103.90","transport":"tcp","asn":8972,"id":"www.schrauben-direkt.com_443_tcp"}],"meta":{"pagination":{"count":1,"page_index":1,"page_size":1,"total":391320572}}}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL + "/api"
	result, err := adapter.Search(context.Background(), `app:"Apache"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("资产数 = %d, want 1", len(result.Assets))
	}
	asset := result.Assets[0]
	if asset.IP != "178.77.103.90" || asset.Port != 443 {
		t.Errorf("基础字段不对：%+v", asset)
	}
	if asset.Protocol != "http/ssl" {
		t.Errorf("Protocol = %q, want http/ssl（v1 用 service.name，不是 transport）", asset.Protocol)
	}
	if asset.ID != "quake_www.schrauben-direkt.com_443_tcp" {
		t.Errorf("ID 要用上游的 id（带传输协议），实际是 %q", asset.ID)
	}
	// asn 上游发成 JSON 数字 8972。必须是字符串：executor.extractString 只认
	// string，数字原样进 extra 会被静默丢掉，下游看起来和"这家没有 ASN"一样。
	if asset.Extra["asn"] != "8972" {
		t.Errorf("asn 要进 extra 且是字符串，实际是 %#v", asset.Extra["asn"])
	}
	if asset.Extra["org"] != "Host Europe GmbH" {
		t.Errorf("org 要进 extra，实际是 %v", asset.Extra["org"])
	}
	if asset.Extra["transport"] != "tcp" {
		t.Errorf("transport 要进 extra（协议位已经被 service.name 占了），实际是 %v", asset.Extra["transport"])
	}
	if result.Pagination.UpstreamTotal != 391320572 {
		t.Errorf("UpstreamTotal = %d, want 391320572", result.Pagination.UpstreamTotal)
	}
}

// 不发 include 之后上游按默认集合返回，v1 能读到的字段这里也要能读到：
// domain / url / location.* / service.http.status_code，以及三层里没声明的键。
// 这条同时盯住"闭枚举 + 猜字段名"这个反复出事的写法——现在上游加字段不需要改
// 结构体就能被看见。
func TestQuakeSearchCapturesFieldsBeyondTheDeclaredSet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":[{
			"ip":"1.2.3.4","port":"443","hostname":"example.com","domain":"example.com",
			"url":"https://example.com","time":"2026-08-06 09:00:00",
			"asn":"AS12345","org":"Example Org","isp":"Example ISP",
			"service":{"name":"https","status_code":200,"banner":"HTTP/1.1 200 OK",
			           "http":{"title":"Example","server":"nginx","host":"www.example.com","status_code":201,"favicon_hash":-1234}},
			"location":{"country_code":"CN","country_cn":"中国","province_cn":"浙江","city_cn":"杭州","region_code":"33"}
		}],"meta":{"pagination":{"total":1}}}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL + "/api"
	result, err := adapter.Search(context.Background(), `domain:"example.com"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("资产数 = %d, want 1", len(result.Assets))
	}
	asset := result.Assets[0]

	if asset.Host != "www.example.com" {
		t.Errorf("Host = %q, want www.example.com", asset.Host)
	}
	if asset.Port != 443 {
		t.Errorf("Port = %d, want 443（字符串形态的 port 也要能读）", asset.Port)
	}
	if asset.StatusCode != 201 {
		t.Errorf("StatusCode = %d, want 201（http.status_code 优先于 service.status_code）", asset.StatusCode)
	}
	if asset.Title != "Example" || asset.Server != "nginx" {
		t.Errorf("title/server 不对：%q / %q", asset.Title, asset.Server)
	}

	want := map[string]interface{}{
		"domain":       "example.com",
		"url":          "https://example.com",
		"time":         "2026-08-06 09:00:00",
		"isp":          "Example ISP",
		"favicon_hash": "-1234", // http 层没声明的键
		"country":      "CN",
		"country_cn":   "中国",
		"region":       "浙江",
		"city":         "杭州",
		"region_code":  "33", // location 层没声明的键
	}
	for k, v := range want {
		if asset.Extra[k] != v {
			t.Errorf("Extra[%q] = %#v, want %#v", k, asset.Extra[k], v)
		}
	}
	if asset.Banner != "HTTP/1.1 200 OK" {
		t.Errorf("Banner = %q, want service.banner", asset.Banner)
	}
}

// 语法速查表 2026-10-12 被实测改写过两处，两处都与旧文档相反。这条测试防止有人
// 照着旧文档把它们改回去——改回去等于教 agent 把合法查询判成非法。
func TestQuakeSyntaxSheetRecordsTheMeasuredFacts(t *testing.T) {
	syntax := NewQuakeAdapter("test-key").Capabilities().QuerySyntax

	if !strings.Contains(syntax.Operators, "&&") {
		t.Error("实测 && 被接受（与 AND 命中同一批），运算符清单里必须有它")
	}
	if !strings.Contains(syntax.Operators, "||") {
		t.Error("实测 || 被接受（与 OR 命中同一批），运算符清单里必须有它")
	}
	if strings.Contains(syntax.Quoting, "会被拒") {
		t.Errorf("实测 port:\"443\" 与 port:443 命中同一批 1252479557 条，引号不影响数值字段；这条说法是错的：%s", syntax.Quoting)
	}
	if !strings.Contains(syntax.Notes, "旧文档") {
		t.Error("Notes 要写清哪两处是按实测纠正旧文档的，否则下次又被改回去")
	}
	if !strings.Contains(syntax.Notes, "app=\"Apache\"") {
		t.Error("Notes 要保留等号写法这个坑：不报错但一条都不返回")
	}
	if !strings.Contains(syntax.Provenance, "逐条回跑") {
		t.Errorf("Quake 是唯一真跑过的，来源标注要说明：%s", syntax.Provenance)
	}
}
