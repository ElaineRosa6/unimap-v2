package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Hunter 在搜索响应里直接回自己的消耗计数，这里照原样记录：键用上游的字段名，
// 值不做换算，也不拿配置单价去凑一个"本次扣费"。
func TestHunterCostKeepsUpstreamCountersVerbatim(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     map[string]float64
	}{
		{
			name:     "string counters",
			response: `{"code":200,"data":{"total":0,"arr":[],"consume_quota":"3","rest_quota":"96"}}`,
			want:     map[string]float64{"consume_quota": 3, "rest_quota": 96},
		},
		{
			name:     "number counters",
			response: `{"code":200,"data":{"total":0,"arr":[],"consume_quota":3,"rest_quota":96}}`,
			want:     map[string]float64{"consume_quota": 3, "rest_quota": 96},
		},
		{
			name:     "only one counter present",
			response: `{"code":200,"data":{"total":0,"arr":[],"rest_quota":"96"}}`,
			want:     map[string]float64{"rest_quota": 96},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()

			adapter := NewHunterAdapter("test-key")
			adapter.baseURL = server.URL
			result, err := adapter.Search(context.Background(), `ip="192.0.2.1"`, SearchOptions{Page: 1, PageSize: 1})
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			if !result.Cost.Known {
				t.Fatalf("upstream counters must be recorded as known: %+v", result.Cost)
			}
			if result.Cost.Source == "" {
				t.Fatal("known consumption must name the response it came from")
			}
			if len(result.Cost.UpstreamReport) != len(tc.want) {
				t.Fatalf("report = %v, want %v", result.Cost.UpstreamReport, tc.want)
			}
			for key, want := range tc.want {
				got, ok := result.Cost.UpstreamReport[key]
				if !ok || got != want {
					t.Fatalf("report[%q] = %v (present=%t), want %v", key, got, ok, want)
				}
			}
		})
	}
}

// 上游没给消耗计数时，结果是显式未知：不是 0，也不是 CostModel 乘条数估出来的数。
func TestSearchCostStaysUnknownWithoutUpstreamCounters(t *testing.T) {
	tests := []struct {
		name     string
		response string
		search   func(t *testing.T, endpoint string) *SearchResult
	}{
		{
			name:     "fofa api key",
			response: `{"error":false,"size":0,"results":[]}`,
			search: func(t *testing.T, endpoint string) *SearchResult {
				t.Helper()
				adapter := NewFofaAdapter("test-key", "")
				adapter.baseURL = endpoint
				// 这里直接指向上游桩，绕过了构造函数按站点判定邮箱要求的逻辑。
				adapter.authed = true
				result, err := adapter.Search(context.Background(), `ip="192.0.2.1"`, SearchOptions{Page: 1, PageSize: 1})
				if err != nil {
					t.Fatalf("fofa Search() error = %v", err)
				}
				return result
			},
		},
		{
			name:     "quake cookie",
			response: `{"code":"0","data":[],"meta":{"pagination":{"total":0}}}`,
			search: func(t *testing.T, endpoint string) *SearchResult {
				t.Helper()
				adapter := NewQuakeAdapterWithCookie([]CookieConfig{{Name: "sid", Value: "test", Domain: "127.0.0.1", Path: "/"}})
				adapter.baseURL = endpoint
				result, err := adapter.Search(context.Background(), `ip:"192.0.2.1"`, SearchOptions{Page: 1, PageSize: 1})
				if err != nil {
					t.Fatalf("quake Search() error = %v", err)
				}
				return result
			},
		},
		{
			name:     "zoomeye api key",
			response: `{"code":60000,"total":0,"data":[]}`,
			search: func(t *testing.T, endpoint string) *SearchResult {
				t.Helper()
				adapter := NewZoomEyeAdapter("test-key")
				adapter.baseURL = endpoint
				result, err := adapter.Search(context.Background(), `ip:"192.0.2.1"`, SearchOptions{Page: 1, PageSize: 1})
				if err != nil {
					t.Fatalf("zoomeye Search() error = %v", err)
				}
				return result
			},
		},
		{
			name:     "shodan api key",
			response: `{"total":0,"matches":[]}`,
			search: func(t *testing.T, endpoint string) *SearchResult {
				t.Helper()
				adapter := NewShodanAdapter("test-key")
				adapter.authed = true
				adapter.baseURL = endpoint
				result, err := adapter.Search(context.Background(), `port:443`, SearchOptions{Page: 1, PageSize: 1})
				if err != nil {
					t.Fatalf("shodan Search() error = %v", err)
				}
				return result
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()

			result := tc.search(t, server.URL)
			if result.Cost.Known {
				t.Fatalf("no upstream counter was sent, so cost must stay unknown: %+v", result.Cost)
			}
			if len(result.Cost.UpstreamReport) != 0 || result.Cost.Source != "" {
				t.Fatalf("unknown cost must carry no numbers: %+v", result.Cost)
			}
			if len(result.Assets) != 0 {
				t.Fatalf("unexpected assets: %+v", result.Assets)
			}
		})
	}
}

// 只接受上游实际用过的两种形状：JSON 数字和十进制字符串。其余形状报"看不懂"，
// 不猜一个数字出来。
func TestParseUpstreamNumberOnlyAcceptsShapesItCanRead(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		want  float64
		known bool
	}{
		{"json number", `3`, 3, true},
		{"decimal string", `"3"`, 3, true},
		{"fractional string", `"3.5"`, 3.5, true},
		{"padded string", `" 12 "`, 12, true},
		{"absent", ``, 0, false},
		{"null", `null`, 0, false},
		{"empty string", `""`, 0, false},
		{"non-numeric string", `"abc"`, 0, false},
		{"object", `{"day":1}`, 0, false},
		{"boolean", `true`, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, known := parseUpstreamNumber(json.RawMessage(tc.raw))
			if known != tc.known || (known && got != tc.want) {
				t.Fatalf("parseUpstreamNumber(%s) = (%v, %t), want (%v, %t)", tc.raw, got, known, tc.want, tc.known)
			}
		})
	}
}
