package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 官方 fofa.info 与第三方兼容端点的 results 形状不一样：官方把 port、status_code
// 这类列发成 JSON 数字，第三方 23 列全是字符串（v1 的实测抓包
// artifacts/km-mobile-survey-2026-09-24/raw/fofa_p1.json，第一行就是
// ["203.0.113.10","443","https","example.org",...]）。
// 这里两种形状都要能搜出资产，而不是其中一种让整条响应解析失败。
func TestFofaSearchAcceptsBothColumnShapes(t *testing.T) {
	shapes := []struct {
		name string
		body string
	}{
		{
			// v1 的 adapter_test.go:425 就是这个形状。
			name: "官方数字列",
			body: `{"error":false,"size":1,"results":[["1.2.3.4",80,"http","example.com","Title","nginx","header","CN","Beijing","Beijing","<html>ok</html>","-1","cert",200]]}`,
		},
		{
			name: "第三方字符串列",
			body: `{"error":false,"size":1,"results":[["1.2.3.4","80","http","example.com","Title","nginx","header","CN","Beijing","Beijing","<html>ok</html>","-1","cert","200"]]}`,
		},
	}

	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(shape.body))
			}))
			defer server.Close()

			adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
			if err := adapter.Authenticate(context.Background()); err != nil {
				t.Fatalf("Authenticate() error = %v", err)
			}
			result, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if len(result.Assets) != 1 {
				t.Fatalf("got %d assets, want 1: %+v", len(result.Assets), result.Assets)
			}

			asset := result.Assets[0]
			if asset.IP != "1.2.3.4" {
				t.Errorf("IP = %q, want 1.2.3.4", asset.IP)
			}
			if asset.Port != 80 {
				t.Errorf("Port = %d, want 80", asset.Port)
			}
			if asset.Title != "Title" {
				t.Errorf("Title = %q, want Title", asset.Title)
			}
			if asset.Server != "nginx" {
				t.Errorf("Server = %q, want nginx", asset.Server)
			}
		})
	}
}

// host 列是裸主机名，必须落进 Host：落进 URL 的话 url.Parse 认不出主机名，
// processor.recordHostEvidence 又只读 Host，FOFA 报的主机名会整批从主机证据里
// 消失。URL 留空，因为 FOFA 不发 URL。
func TestFofaSearchPutsHostColumnIntoHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["203.0.113.10","443","https","example.org","标题","nginx","Server: nginx","中国","云南","昆明"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	result, err := adapter.Search(context.Background(), `ip="203.0.113.10"`, SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("got %d assets, want 1", len(result.Assets))
	}

	asset := result.Assets[0]
	if asset.Host != "example.org" {
		t.Errorf("Host = %q, want example.org", asset.Host)
	}
	if asset.URL != "" {
		t.Errorf("URL = %q, want empty (FOFA sends no URL)", asset.URL)
	}
	if asset.Port != 443 {
		t.Errorf("Port = %d, want 443", asset.Port)
	}
}

// 上游少给几列时这一行还应该出来，只是缺的字段是空的；空 IP 的行仍然丢掉
// （v1 的 normalizeFofaItem 同样跳过 item.IP == ""）。
func TestFofaSearchSurvivesShortRowsAndSkipsEmptyIP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":2,"results":[["5.6.7.8","8443"],[null,"80","http","only-host.test"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	result, err := adapter.Search(context.Background(), `ip="5.6.7.8"`, SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("got %d assets, want 1 (the empty-IP row must be dropped): %+v", len(result.Assets), result.Assets)
	}
	if result.Assets[0].Port != 8443 {
		t.Errorf("Port = %d, want 8443", result.Assets[0].Port)
	}
}

// 请求的 fields 与解析用的列序必须是同一个来源，否则改一处漏一处就让整列错位，
// 而错位不报错。这里断言请求里真的带上了全量档的每一个字段。
func TestFofaSearchRequestsEveryFieldItParses(t *testing.T) {
	var gotFields string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFields = r.URL.Query().Get("fields")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if _, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10}); err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	// 期望值从包级字段表推出来，而不是在这里重抄一份：抄一份就成了第二个来源，
	// 正是这个测试要防的那件事。
	want := strings.Join(fofaFieldsFull, ",")
	if gotFields != want {
		t.Errorf("fields = %q, want %q", gotFields, want)
	}
	if len(fofaFieldsFull) != len(fofaFieldsBase)+3 {
		t.Errorf("fofaFieldsFull has %d entries, want %d", len(fofaFieldsFull), len(fofaFieldsBase)+3)
	}
}

// body、icon_hash 与 cert 必须真的落进 Extra：不请求这三列的话，下游的正文
// 核对与 correlationFingerprints 永远看不到 FOFA 的数据，而"没请求"和"上游
// 没返回"在结果里长得一模一样。
func TestFofaSearchPutsBodyAndBothFingerprintsIntoExtra(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// 十三列按全量档的顺序：前十个基础字段，再加 body、icon_hash、cert。
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["1.2.3.4","443","https","example.com","Title","nginx","Server: nginx","CN","Beijing","Beijing","<html>Admin</html>","-1234567890","CN=example.com"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	result, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("got %d assets, want 1", len(result.Assets))
	}

	extra := result.Assets[0].Extra
	if got := extra["body"]; got != "<html>Admin</html>" {
		t.Errorf("body = %v, want the upstream body", got)
	}
	if got := extra["icon_hash"]; got != "-1234567890" {
		t.Errorf("icon_hash = %v, want -1234567890", got)
	}
	if got := extra["cert"]; got != "CN=example.com" {
		t.Errorf("cert = %v, want CN=example.com", got)
	}
}

// 全量档撞权限错时要降一档重试，而不是把这次搜索判失败：没有 icon_hash 权限的 Key
// 仍然能用其余十个字段，直接失败等于把 FOFA 现在能用的状态弄坏。
func TestFofaSearchDegradesFieldsOnPermissionError(t *testing.T) {
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Query().Get("fields"))
		w.Header().Set("Content-Type", "application/json")
		if len(requested) == 1 {
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"[820001] 没有权限"}`))
			return
		}
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["1.2.3.4","443","https","example.com","Title","nginx","Server: nginx","CN","Beijing","Beijing","1.2.3.4:443 body"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	result, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("got %d assets, want 1", len(result.Assets))
	}
	if len(requested) != 2 {
		t.Fatalf("made %d requests, want 2 (full tier then base tier)", len(requested))
	}
	if requested[0] != strings.Join(fofaFieldsFull, ",") {
		t.Errorf("first request fields = %q, want the full tier", requested[0])
	}
	if requested[1] != strings.Join(fofaFieldsBody, ",") {
		t.Errorf("retry fields = %q, want the body tier", requested[1])
	}
	// 只丢了指纹列，正文仍要保留：降到基础档会让有正文权益的 Key 白丢这一列。
	if got := result.Assets[0].Extra["body"]; got != "1.2.3.4:443 body" {
		t.Errorf("body = %v, want it to survive fingerprint degradation", got)
	}
	if _, ok := result.Assets[0].Extra["cert"]; ok {
		t.Error("cert should be absent, not empty, when that tier is denied")
	}
}

// 正文档与指纹档是可独立失败的两种权益：正文档也被拒时必须继续走到指纹档，
// 两者都被拒时才落到基础档。只测全量→正文会漏掉这个组合。
func TestFofaSearchDegradesThroughBodyAndFingerprintTiers(t *testing.T) {
	tests := []struct {
		name         string
		deniedTiers  int
		wantFields   []string
		wantBody     bool
		wantIconHash bool
		wantCert     bool
	}{
		{
			name:         "body denied, fingerprints available",
			deniedTiers:  2,
			wantFields:   []string{strings.Join(fofaFieldsFull, ","), strings.Join(fofaFieldsBody, ","), strings.Join(fofaFieldsFingerprints, ",")},
			wantIconHash: true,
			wantCert:     true,
		},
		{
			name:        "body and fingerprints denied, base available",
			deniedTiers: 3,
			wantFields:  []string{strings.Join(fofaFieldsFull, ","), strings.Join(fofaFieldsBody, ","), strings.Join(fofaFieldsFingerprints, ","), strings.Join(fofaFieldsBase, ",")},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var requested []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fields := strings.Split(r.URL.Query().Get("fields"), ",")
				requested = append(requested, strings.Join(fields, ","))
				w.Header().Set("Content-Type", "application/json")
				if len(requested) <= tc.deniedTiers {
					_, _ = w.Write([]byte(`{"error":true,"errmsg":"[820001] 没有权限"}`))
					return
				}
				fixture := map[string]string{
					"ip": "1.2.3.4", "port": "443", "protocol": "https", "host": "example.com",
					"title": "Title", "server": "nginx", "header": "Server: nginx",
					"country_name": "CN", "region": "Beijing", "city": "Beijing",
					"body": "body", "icon_hash": "-1234567890", "cert": "CN=example.com",
				}
				row := make([]string, len(fields))
				for i, field := range fields {
					row[i] = fixture[field]
				}
				payload, _ := json.Marshal(map[string]interface{}{"error": false, "size": 1, "results": [][]string{row}})
				_, _ = w.Write(payload)
			}))
			defer server.Close()

			adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
			if err := adapter.Authenticate(context.Background()); err != nil {
				t.Fatalf("Authenticate() error = %v", err)
			}
			result, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if got := strings.Join(requested, "\n"); got != strings.Join(tc.wantFields, "\n") {
				t.Fatalf("requested fields = %q, want %q", got, strings.Join(tc.wantFields, "\n"))
			}
			if len(result.Assets) != 1 {
				t.Fatalf("got %d assets, want 1", len(result.Assets))
			}
			extra := result.Assets[0].Extra
			if _, ok := extra["body"]; ok != tc.wantBody {
				t.Errorf("body present = %v, want %v", ok, tc.wantBody)
			}
			if _, ok := extra["icon_hash"]; ok != tc.wantIconHash {
				t.Errorf("icon_hash present = %v, want %v", ok, tc.wantIconHash)
			}
			if _, ok := extra["cert"]; ok != tc.wantCert {
				t.Errorf("cert present = %v, want %v", ok, tc.wantCert)
			}
		})
	}
}

// 降档结论要被记住：不记的话每一次搜索都要先白发一个必失败的全量档请求，
// 既烧一次配额又把每次搜索都拖慢一轮。
func TestFofaSearchRemembersDegradedFields(t *testing.T) {
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Query().Get("fields"))
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Query().Get("fields"), "icon_hash") {
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"[820001] 没有权限"}`))
			return
		}
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["1.2.3.4","443","https","example.com","Title","nginx","Server: nginx","CN","Beijing","Beijing"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	// 三次搜索：第一次撞权限降档，后两次应该直接请求基础档，一次都不多发。
	for i := 0; i < 3; i++ {
		if _, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10}); err != nil {
			t.Fatalf("Search() #%d error = %v", i+1, err)
		}
	}

	if len(requested) != 4 {
		t.Fatalf("made %d requests, want 4 (one degrade plus three base-tier searches)", len(requested))
	}
	for i, fields := range requested[1:] {
		if strings.Contains(fields, "icon_hash") {
			t.Errorf("request #%d still asks for icon_hash: %q", i+2, fields)
		}
	}
}

// 撞到字段权限错本身就是"全量档用不了"的证据，与降档重试成不成功无关。反过来做
// （重试成功才记）会把一次瞬时失败——超时、连接被重置——留在 fieldsDegraded = false
// 上，于是后面每一次搜索都要再白发一个必失败的全量档请求。
func TestFofaSearchRemembersDegradedFieldsEvenWhenRetryFails(t *testing.T) {
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fields := r.URL.Query().Get("fields")
		requested = append(requested, fields)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(fields, "icon_hash") {
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"[820001] 没有权限"}`))
			return
		}
		if len(requested) == 2 {
			// 基础档的第一次重试撞上一次瞬时失败：问题不在字段上，这次搜索是失败的。
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"upstream busy"}`))
			return
		}
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["1.2.3.4","443","https","example.com","Title","nginx","Server: nginx","CN","Beijing","Beijing"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if _, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10}); err == nil {
		t.Fatal("Search() error = nil, want the base-tier failure to surface")
	}
	// 第二次搜索：权限结论已经记下了，不该再要一次全量档。
	if _, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10}); err != nil {
		t.Fatalf("Search() #2 error = %v", err)
	}

	if len(requested) != 3 {
		t.Fatalf("made %d requests, want 3 (full tier, failed base-tier retry, base tier)", len(requested))
	}
	for i, fields := range requested[1:] {
		if strings.Contains(fields, "icon_hash") {
			t.Errorf("request #%d still asks for icon_hash: %q", i+2, fields)
		}
	}
}

// HTTP 层的权限错不是字段档位的问题：这把 Key 根本不能调用，降档重发一次只是把
// 同一个失败再撞一遍，还会让池子以为多试了一次。只有 HTTP 200 里的业务权限错
// 才该降档。
func TestFofaSearchDoesNotDegradeOnHTTPForbidden(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusForbidden)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"权限不足"}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if _, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10}); err == nil {
		t.Fatal("Search() error = nil, want the forbidden failure")
	}
	if requests != 1 {
		t.Errorf("made %d requests, want 1 (a 403 is not a field-tier problem)", requests)
	}
}

// 820001 也会单独出现、不带中文说明，所以错误码本身要能认出权限错。只认中文的
// 话，这种形状每次都会先失败一次再降档——而它本该第一次就降。
func TestFofaSearchDegradesOnBareErrorCode(t *testing.T) {
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Query().Get("fields"))
		w.Header().Set("Content-Type", "application/json")
		if len(requested) == 1 {
			_, _ = w.Write([]byte(`{"error":true,"errmsg":"[820001]"}`))
			return
		}
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["1.2.3.4","443","https","example.com","Title","nginx","Server: nginx","CN","Beijing","Beijing"]]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	result, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(result.Assets) != 1 {
		t.Fatalf("got %d assets, want 1 (bare 820001 must still degrade and retry)", len(result.Assets))
	}
	if len(requested) != 2 {
		t.Fatalf("made %d requests, want 2", len(requested))
	}
}

// 只有权限错才降档。别的业务错（语法错、积分不足）照原样报出去：对它们重试一次
// 基础档不只白烧一个请求，还会把真正的失败原因换成降档那一次的结果。
func TestFofaSearchDoesNotRetryOtherBusinessErrors(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"积分不足"}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	_, err := adapter.Search(context.Background(), `ip="1.2.3.4"`, SearchOptions{Page: 1, PageSize: 10})
	if err == nil {
		t.Fatal("Search() error = nil, want the upstream business error")
	}
	if !strings.Contains(err.Error(), "积分不足") {
		t.Errorf("error = %v, want it to name the upstream reason", err)
	}
	if requests != 1 {
		t.Errorf("made %d requests, want 1 (no retry for a non-permission error)", requests)
	}
}

func TestExtractPortFromHost(t *testing.T) {
	cases := []struct {
		host string
		want int
	}{
		{"example.test", 0},
		{"example.test:8443", 8443},
		{"[2001:db8::1]:9000", 9000},
		{"[2001:db8::1]", 0},
		{"2001:db8::1", 0},
		{"example.test:", 0},
		{":8443", 0},
		{"example.test:notaport", 0},
		{"", 0},
	}
	for _, c := range cases {
		if got := extractPortFromHost(c.host); got != c.want {
			t.Errorf("extractPortFromHost(%q) = %d, want %d", c.host, got, c.want)
		}
	}
}
