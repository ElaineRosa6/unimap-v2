//go:build integration

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"gopkg.in/yaml.v3"
)

func TestRealEngineAPIIntegrations(t *testing.T) {
	tests := []struct {
		name        string
		keyEnv      string
		standardEnv string
		queryEnv    string
		query       string
		build       func(string) engine.EngineAdapter
	}{
		{name: "fofa", keyEnv: "UNIMAP_TEST_FOFA_API_KEY", standardEnv: "FOFA_API_KEY", queryEnv: "UNIMAP_TEST_FOFA_QUERY", query: `ip="127.0.0.1"`, build: func(key string) engine.EngineAdapter {
			return engine.NewFofaAdapterWithBaseURL(key, integrationValue("UNIMAP_TEST_FOFA_EMAIL", "FOFA_EMAIL", "fofa_email"), integrationFofaBaseURL())
		}},
		{name: "hunter", keyEnv: "UNIMAP_TEST_HUNTER_API_KEY", standardEnv: "HUNTER_API_KEY", queryEnv: "UNIMAP_TEST_HUNTER_QUERY", query: `ip.ip="127.0.0.1"`, build: func(key string) engine.EngineAdapter { return engine.NewHunterAdapter(key) }},
		{name: "quake", keyEnv: "UNIMAP_TEST_QUAKE_API_KEY", standardEnv: "QUAKE_API_KEY", queryEnv: "UNIMAP_TEST_QUAKE_QUERY", query: `ip:"127.0.0.1"`, build: func(key string) engine.EngineAdapter { return engine.NewQuakeAdapter(key) }},
		{name: "shodan", keyEnv: "UNIMAP_TEST_SHODAN_API_KEY", standardEnv: "SHODAN_API_KEY", queryEnv: "UNIMAP_TEST_SHODAN_QUERY", query: `ip:127.0.0.1`, build: func(key string) engine.EngineAdapter { return engine.NewShodanAdapter(key) }},
		{name: "zoomeye", keyEnv: "UNIMAP_TEST_ZOOMEYE_API_KEY", standardEnv: "ZOOMEYE_API_KEY", queryEnv: "UNIMAP_TEST_ZOOMEYE_QUERY", query: `ip:"127.0.0.1"`, build: func(key string) engine.EngineAdapter { return engine.NewZoomEyeAdapter(key) }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key := integrationValue(tc.keyEnv, tc.standardEnv, tc.name+"_api_key")
			if key == "" {
				t.Skipf("%s/%s is not set and private config has no credential", tc.keyEnv, tc.standardEnv)
			}
			if tc.name == "fofa" && engine.FofaRequiresEmail(integrationFofaBaseURL()) && integrationValue("UNIMAP_TEST_FOFA_EMAIL", "FOFA_EMAIL", "fofa_email") == "" {
				t.Skip("FOFA email is not configured for the official API")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			adapter := tc.build(key)
			if err := adapter.Authenticate(ctx); err != nil {
				t.Fatalf("authenticate: %v", err)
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
			if _, err := adapter.GetQuota(ctx); err != nil {
				t.Fatalf("get quota: %v", err)
			}
		})
	}
}

func TestRealFofaBrowserCookieIntegration(t *testing.T) {
	raw := os.Getenv("UNIMAP_TEST_FOFA_COOKIES_JSON")
	var cookies []engine.CookieConfig
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &cookies); err != nil {
			t.Fatalf("decode cookies: %v", err)
		}
	} else {
		cookies = integrationFofaCookies()
	}
	if len(cookies) == 0 {
		t.Skip("FOFA browser cookies are not configured")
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

func integrationValue(testEnv, standardEnv, configField string) string {
	if value := os.Getenv(testEnv); value != "" {
		return value
	}
	if value := os.Getenv(standardEnv); value != "" {
		return value
	}
	cfg := loadIntegrationConfig()
	switch configField {
	case "fofa_api_key":
		return cfg.Engines.Fofa.APIKey
	case "fofa_email":
		return cfg.Engines.Fofa.Email
	case "hunter_api_key":
		return cfg.Engines.Hunter.APIKey
	case "quake_api_key":
		return cfg.Engines.Quake.APIKey
	case "shodan_api_key":
		return cfg.Engines.Shodan.APIKey
	case "zoomeye_api_key":
		return cfg.Engines.Zoomeye.APIKey
	default:
		return ""
	}
}

func integrationFofaBaseURL() string {
	if value := os.Getenv("UNIMAP_TEST_FOFA_BASE_URL"); value != "" {
		return value
	}
	if value := os.Getenv("FOFA_BASE_URL"); value != "" {
		return value
	}
	return loadIntegrationConfig().Engines.Fofa.BaseURL
}

func integrationFofaCookies() []engine.CookieConfig {
	cfg := loadIntegrationConfig()
	result := make([]engine.CookieConfig, len(cfg.Engines.Fofa.Cookies))
	for i, cookie := range cfg.Engines.Fofa.Cookies {
		result[i] = engine.CookieConfig{Name: cookie.Name, Value: cookie.Value, Domain: cookie.Domain, Path: cookie.Path, HTTPOnly: cookie.HTTPOnly, Secure: cookie.Secure}
	}
	return result
}

func loadIntegrationConfig() config.Config {
	path := os.Getenv("UNIMAP_TEST_CONFIG")
	if path == "" {
		path = filepath.Join("configs", "config.yaml")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return config.Config{}
	}
	var cfg config.Config
	if yaml.Unmarshal(data, &cfg) != nil {
		return config.Config{}
	}
	return cfg
}
