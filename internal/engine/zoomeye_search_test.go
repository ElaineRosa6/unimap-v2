package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
