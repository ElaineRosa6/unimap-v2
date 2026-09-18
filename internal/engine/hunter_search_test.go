package engine

import (
	"context"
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
