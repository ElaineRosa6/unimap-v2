package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFofaRequiresEmail(t *testing.T) {
	tests := []struct {
		baseURL string
		want    bool
	}{
		{baseURL: "https://fofa.info", want: true},
		{baseURL: "https://api.fofa.info/api", want: true},
		{baseURL: "https://fofa.info.example.com", want: false},
		{baseURL: "https://fafaapi.info", want: false},
		{baseURL: "", want: true},
	}
	for _, tc := range tests {
		if got := FofaRequiresEmail(tc.baseURL); got != tc.want {
			t.Errorf("FofaRequiresEmail(%q) = %v, want %v", tc.baseURL, got, tc.want)
		}
	}
}

func TestThirdPartyFofaAuthenticatesWithoutEmail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search/all" {
			t.Errorf("path = %q, want /api/v1/search/all", r.URL.Path)
		}
		if _, exists := r.URL.Query()["email"]; exists {
			t.Errorf("third-party request unexpectedly contains email")
		}
		if r.URL.Query().Get("key") != "test-key" {
			t.Errorf("request key missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	result, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if result == nil {
		t.Fatal("Search() returned nil result")
	}
}

func TestOfficialFofaRejectsMissingEmail(t *testing.T) {
	adapter := NewFofaAdapterWithBaseURL("test-key", "", "https://fofa.info")
	if err := adapter.Authenticate(context.Background()); err == nil {
		t.Fatal("Authenticate() succeeded without email for official FOFA")
	}
}
