package runtime

import (
	"context"
	"sync"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildEngineRegistryPreservesEnabledAndAuthSelection(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "fofa-key"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.BaseURL = "https://fofa.example.test"
	cfg.Engines.Hunter.Enabled = true
	cfg.Engines.Hunter.Cookies = []config.Cookie{{Name: "sid", Value: "cookie", Domain: ".example.test"}}
	cfg.Engines.Quake.Enabled = false
	cfg.Engines.Zoomeye.Enabled = false
	cfg.Engines.Shodan.Enabled = false

	registry := BuildEngineRegistry(cfg)
	assert.Equal(t, []string{"fofa", "hunter"}, registry.ListAdapters())

	fofa, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	assert.True(t, fofa.IsAuthenticated())
	assert.Equal(t, engine.AuthMethodAPIKey, fofa.Meta().AuthMethod)

	hunter, err := registry.GetAdapter("hunter")
	require.NoError(t, err)
	assert.True(t, hunter.IsAuthenticated())
	assert.Equal(t, engine.AuthMethodCookie, hunter.Meta().AuthMethod)
}

func TestConfiguredProxyURLHonorsEnabledGlobalProxy(t *testing.T) {
	cfg := &config.Config{}
	cfg.Proxy.HTTP = "http://proxy.example.test:8080"
	assert.Empty(t, ConfiguredProxyURL(cfg), "disabled proxy must not affect runtime construction")

	cfg.Proxy.Enabled = true
	assert.Equal(t, "http://proxy.example.test:8080", ConfiguredProxyURL(cfg))
	cfg.Proxy.HTTP = ""
	cfg.Proxy.SOCKS5 = "socks5://proxy.example.test:1080"
	assert.Equal(t, "socks5://proxy.example.test:1080", ConfiguredProxyURL(cfg))
}

type queryRecordingAdapter struct {
	name  string
	mu    sync.Mutex
	query string
}

func (a *queryRecordingAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: a.name, Enabled: true, AuthMethod: engine.AuthMethodNone}
}

func (a *queryRecordingAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: a.name}
}

func (a *queryRecordingAdapter) Authenticate(context.Context) error { return nil }

func (a *queryRecordingAdapter) Search(_ context.Context, query string, _ engine.SearchOptions) (*engine.SearchResult, error) {
	a.mu.Lock()
	a.query = query
	a.mu.Unlock()
	return &engine.SearchResult{}, nil
}

func (a *queryRecordingAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: a.name}, nil
}

func (a *queryRecordingAdapter) IsAuthenticated() bool { return true }
func (a *queryRecordingAdapter) SetProxy(string)       {}

func (a *queryRecordingAdapter) recordedQuery() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.query
}

func TestQueryServiceAdapterPreservesNativeQueryMap(t *testing.T) {
	registry := engine.NewEngineRegistry()
	fofa := &queryRecordingAdapter{name: "fofa"}
	hunter := &queryRecordingAdapter{name: "hunter"}
	registry.Register("fofa", fofa)
	registry.Register("hunter", hunter)

	adapter := NewQueryServiceAdapter(service.NewV2QueryService(registry))
	_, errors, stats, err := adapter.ExecuteNativeQuery(context.Background(), map[string]string{
		"hunter": "web.title=TARGET",
		"fofa":   "title=TARGET && port=443",
	}, 20)
	require.NoError(t, err)
	assert.Empty(t, errors)
	assert.Equal(t, map[string]int{"fofa": 0, "hunter": 0}, stats)
	assert.Equal(t, "title=TARGET && port=443", fofa.recordedQuery())
	assert.Equal(t, "web.title=TARGET", hunter.recordedQuery())
}
