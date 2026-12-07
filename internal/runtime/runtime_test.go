package runtime

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestBuildEngineRegistryPreservesEnabledAndAuthSelection(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "fofa-key"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.BaseURL = "https://fofa.example.test"
	cfg.Engines.Hunter.Enabled = true
	cfg.Engines.Hunter.APIKey = "hunter-key"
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
	assert.Equal(t, engine.AuthMethodAPIKey, hunter.Meta().AuthMethod)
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
	name   string
	mu     sync.Mutex
	query  string
	opts   engine.SearchOptions
	assets []*model.Asset
}

func (a *queryRecordingAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: a.name, Enabled: true, AuthMethod: engine.AuthMethodNone}
}

func (a *queryRecordingAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: a.name}
}

func (a *queryRecordingAdapter) Authenticate(context.Context) error { return nil }

func (a *queryRecordingAdapter) Search(_ context.Context, query string, opts engine.SearchOptions) (*engine.SearchResult, error) {
	a.mu.Lock()
	a.query = query
	a.opts = opts
	a.mu.Unlock()
	return &engine.SearchResult{Assets: a.assets}, nil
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

func (a *queryRecordingAdapter) recordedOptions() engine.SearchOptions {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts
}

// totals reduces the per-engine evidence to the counts the older assertions
// talked about, so those assertions keep checking the same thing.
func totals(stats map[string]executor.EngineResultStats) map[string]int {
	out := make(map[string]int, len(stats))
	for name, source := range stats {
		out[name] = source.TotalAssets
	}
	return out
}

func TestQueryServiceAdapterPreservesNativeQueryMap(t *testing.T) {
	registry := engine.NewEngineRegistry()
	fofa := &queryRecordingAdapter{name: "fofa"}
	hunter := &queryRecordingAdapter{name: "hunter"}
	registry.Register("fofa", fofa)
	registry.Register("hunter", hunter)

	svc := service.NewV2QueryService(registry)
	svc.AllowPrivateVerifyForTesting(true)
	adapter := NewQueryServiceAdapter(svc)
	native, err := adapter.ExecuteNativeQuery(context.Background(), skill.QueryOptions{
		Queries: map[string]string{
			"hunter": "web.title=TARGET",
			"fofa":   "title=TARGET && port=443",
		},
		PageSize: 20,
	})
	require.NoError(t, err)
	assert.Empty(t, native.Errors)
	assert.Equal(t, map[string]int{"fofa": 0, "hunter": 0}, totals(native.Sources))
	assert.Equal(t, "title=TARGET && port=443", fofa.recordedQuery())
	assert.Equal(t, "web.title=TARGET", hunter.recordedQuery())
	assert.Equal(t, engine.SearchOptions{Page: 1, PageSize: 20}, fofa.recordedOptions(), "page_size must reach the adapter untouched")
}

// TestQueryServiceAdapterReturnsProcessedAssets pins the reason the adapter
// returns ProcessedAssets rather than raw assets: an LLM consuming the Skill
// must see the reliability and cross-validation the server computed.
func TestQueryServiceAdapterReturnsProcessedAssets(t *testing.T) {
	shared := &model.Asset{IP: "203.0.113.10", Port: 443, Protocol: "https", Title: "shared"}
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", &queryRecordingAdapter{name: "fofa", assets: []*model.Asset{shared}})
	registry.Register("hunter", &queryRecordingAdapter{name: "hunter", assets: []*model.Asset{shared}})
	svc := service.NewV2QueryService(registry)
	svc.AllowPrivateVerifyForTesting(true)
	adapter := NewQueryServiceAdapter(svc)
	queries := map[string]string{"fofa": "ip=203.0.113.10", "hunter": "ip=203.0.113.10"}

	native, err := adapter.ExecuteNativeQuery(context.Background(), skill.QueryOptions{
		Queries:  queries,
		PageSize: 20,
		Mode:     string(executor.ModePassive),
	})
	require.NoError(t, err)
	assert.Empty(t, native.Errors)
	assert.Equal(t, map[string]int{"fofa": 1, "hunter": 1}, totals(native.Sources))

	assets, ok := native.Assets.([]*processor.ProcessedAsset)
	require.True(t, ok, "the Skill must receive processed assets, not raw engine output")
	require.Len(t, assets, 1, "the same ip:port from two engines is one asset")
	assert.Equal(t, "203.0.113.10", assets[0].IP)
	assert.Equal(t, 2, assets[0].SourceCount)
	assert.ElementsMatch(t, []string{"fofa", "hunter"}, assets[0].Sources)
	assert.Equal(t, processor.ReliabilityL0, assets[0].Reliability, "passive mode performs no verification")

	// ReliabilityL0 cannot clear a floor of L1, so an honoured floor empties the
	// result. An ignored floor would still return the unverified asset.
	filtered, err := adapter.ExecuteNativeQuery(context.Background(), skill.QueryOptions{
		Queries:        queries,
		PageSize:       20,
		Mode:           string(executor.ModePassive),
		MinReliability: int(processor.ReliabilityL1),
	})
	require.NoError(t, err)
	assert.Empty(t, filtered.Assets.([]*processor.ProcessedAsset), "min_reliability must reach the executor")
}

// TestQueryServiceAdapterVerifiesWhenAsked uses an in-process listener so the
// verification path is exercised without depending on the public network.
func TestQueryServiceAdapterVerifiesWhenAsked(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	open := &model.Asset{IP: "127.0.0.1", Port: port, Protocol: "tcp"}
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", &queryRecordingAdapter{name: "fofa", assets: []*model.Asset{open}})
	registry.Register("hunter", &queryRecordingAdapter{name: "hunter", assets: []*model.Asset{open}})
	svc := service.NewV2QueryService(registry)
	svc.AllowPrivateVerifyForTesting(true)
	adapter := NewQueryServiceAdapter(svc)

	native, err := adapter.ExecuteNativeQuery(context.Background(), skill.QueryOptions{
		Queries:        map[string]string{"fofa": "ip=127.0.0.1", "hunter": "ip=127.0.0.1"},
		PageSize:       20,
		Mode:           string(executor.ModePassive),
		VerifyAlive:    true,
		MinReliability: int(processor.ReliabilityL1),
	})
	require.NoError(t, err)

	assets := native.Assets.([]*processor.ProcessedAsset)
	require.Len(t, assets, 1, "a listening port must survive the L1 floor")
	assert.True(t, assets[0].Verified, "verify_alive must reach the executor")
	assert.Equal(t, processor.ReliabilityL2, assets[0].Reliability, "two sources plus verification")
}

func TestBuildPDToolsManagerWiresNucleiTemplatesDir(t *testing.T) {
	allowedRoot := t.TempDir()
	insideDir := filepath.Join(allowedRoot, "cves")
	require.NoError(t, os.MkdirAll(insideDir, 0o755))
	outsideDir := t.TempDir()

	rawYAML := "pdtools:\n  nuclei:\n    enabled: true\n    binary_path: unimap-missing-nuclei-bin\n    templates_dir: " + allowedRoot + "\n"
	var cfg config.Config
	require.NoError(t, yaml.Unmarshal([]byte(rawYAML), &cfg))
	require.Equal(t, allowedRoot, cfg.PDTools.Nuclei.TemplatesDir)

	mgr := BuildPDToolsManager(&cfg)

	_, err := mgr.RunNuclei(context.Background(), []string{"https://example.com"}, outsideDir, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "escapes configured templates directory")

	_, err = mgr.RunNuclei(context.Background(), []string{"https://example.com"}, insideDir, nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "templates_path")
	assert.NotContains(t, err.Error(), "templates_dir")
}
