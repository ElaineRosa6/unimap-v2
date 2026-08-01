//go:build integration

package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

func TestRealEngineAPIIntegrations(t *testing.T) {
	tests := []struct {
		name     string
		keyEnv   string
		queryEnv string
		query    string
		build    func(string) engine.EngineAdapter
	}{
		{name: "fofa", keyEnv: "UNIMAP_TEST_FOFA_API_KEY", queryEnv: "UNIMAP_TEST_FOFA_QUERY", query: `ip="127.0.0.1"`, build: func(key string) engine.EngineAdapter {
			return engine.NewFofaAdapter(key, os.Getenv("UNIMAP_TEST_FOFA_EMAIL"))
		}},
		{name: "hunter", keyEnv: "UNIMAP_TEST_HUNTER_API_KEY", queryEnv: "UNIMAP_TEST_HUNTER_QUERY", query: `ip.ip="127.0.0.1"`, build: func(key string) engine.EngineAdapter { return engine.NewHunterAdapter(key) }},
		{name: "quake", keyEnv: "UNIMAP_TEST_QUAKE_API_KEY", queryEnv: "UNIMAP_TEST_QUAKE_QUERY", query: `ip:"127.0.0.1"`, build: func(key string) engine.EngineAdapter { return engine.NewQuakeAdapter(key) }},
		{name: "shodan", keyEnv: "UNIMAP_TEST_SHODAN_API_KEY", queryEnv: "UNIMAP_TEST_SHODAN_QUERY", query: `ip:127.0.0.1`, build: func(key string) engine.EngineAdapter { return engine.NewShodanAdapter(key) }},
		{name: "zoomeye", keyEnv: "UNIMAP_TEST_ZOOMEYE_API_KEY", queryEnv: "UNIMAP_TEST_ZOOMEYE_QUERY", query: `ip:"127.0.0.1"`, build: func(key string) engine.EngineAdapter { return engine.NewZoomEyeAdapter(key) }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key := os.Getenv(tc.keyEnv)
			if key == "" {
				t.Skipf("%s is not set", tc.keyEnv)
			}
			if tc.name == "fofa" && os.Getenv("UNIMAP_TEST_FOFA_EMAIL") == "" {
				t.Skip("UNIMAP_TEST_FOFA_EMAIL is not set")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			adapter := tc.build(key)
			if err := adapter.Authenticate(ctx); err != nil {
				t.Fatalf("authenticate: %v", err)
			}
			if _, err := adapter.GetQuota(ctx); err != nil {
				t.Fatalf("get quota: %v", err)
			}
			query := os.Getenv(tc.queryEnv)
			if query == "" {
				query = tc.query
			}
			result, err := adapter.Search(ctx, query, engine.SearchOptions{Page: 1, PageSize: 1, MaxAssets: 1})
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			if result == nil {
				t.Fatal("search returned nil result")
			}
		})
	}
}

func TestRealFofaBrowserCookieIntegration(t *testing.T) {
	raw := os.Getenv("UNIMAP_TEST_FOFA_COOKIES_JSON")
	if raw == "" {
		t.Skip("UNIMAP_TEST_FOFA_COOKIES_JSON is not set")
	}
	var cookies []engine.CookieConfig
	if err := json.Unmarshal([]byte(raw), &cookies); err != nil {
		t.Fatalf("decode cookies: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adapter := engine.NewFofaAdapterWithBrowserCookies(cookies)
	if err := adapter.Authenticate(ctx); err != nil {
		t.Fatalf("authenticate browser cookies: %v", err)
	}
	query := os.Getenv("UNIMAP_TEST_FOFA_QUERY")
	if query == "" {
		query = `ip="127.0.0.1"`
	}
	result, err := adapter.Search(ctx, query, engine.SearchOptions{Page: 1, PageSize: 1, MaxAssets: 1})
	if err != nil {
		t.Fatalf("browser-cookie search: %v", err)
	}
	if result == nil || result.Stats == nil || result.Stats.Channel != "cookie" {
		t.Fatalf("unexpected browser-cookie result: %+v", result)
	}
}
