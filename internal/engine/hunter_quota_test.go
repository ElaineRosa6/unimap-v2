package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHunterGetQuotaUsesCurrentEndpoint(t *testing.T) {
	const apiKey = "test-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/userInfo" {
			t.Errorf("path = %q, want /userInfo", r.URL.Path)
		}
		if got := r.URL.Query().Get("api-key"); got != apiKey {
			t.Errorf("api-key = %q, want test key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"rest_free_point":12,"rest_equity_point":30}}`))
	}))
	defer server.Close()

	adapter := NewHunterAdapter(apiKey)
	adapter.baseURL = server.URL
	quota, err := adapter.GetQuota(context.Background())
	if err != nil {
		t.Fatalf("GetQuota() error = %v", err)
	}
	if quota.APIKeyBalance != 42 {
		t.Fatalf("APIKeyBalance = %v, want 42", quota.APIKeyBalance)
	}
}
