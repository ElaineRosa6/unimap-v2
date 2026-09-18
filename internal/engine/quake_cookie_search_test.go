package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQuakeCookieSearchUsesCurrentEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/search/quake_service" {
			t.Errorf("path = %q, want /api/v3/search/quake_service", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"0","data":[],"meta":{"pagination":{"total":0}}}`))
	}))
	defer server.Close()

	adapter := NewQuakeAdapterWithCookie([]CookieConfig{{Name: "sid", Value: "test", Domain: "127.0.0.1", Path: "/"}})
	adapter.baseURL = server.URL
	result, err := adapter.Search(context.Background(), `ip:"127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil || !result.Pagination.UpstreamTotalKnown || result.Pagination.UpstreamTotal != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}
