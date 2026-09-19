package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
)

func TestBuildEngineRegistryBuildsOrderedPoolFromConfigCredentials(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "legacy-key"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.BaseURL = "https://fofa.example.test"
	cfg.Engines.Fofa.Credentials = []config.Credential{
		{APIKey: "second-key", Email: "user@example.test"},
		{ID: "named-key", APIKey: "third-key", Email: "user@example.test", QuotaGroup: "org-a"},
	}

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	pooled, ok := adapter.(*pool.Pool)
	require.True(t, ok, "配了多份凭据的引擎应该注册成池，实际是 %T", adapter)
	assert.Equal(t, []string{"fofa#legacy", "fofa#0", "named-key"}, pooled.IDs(), "legacy 槽位在前，列表按书写顺序")
	assert.True(t, pooled.IsAuthenticated())
	assert.Equal(t, "fofa", pooled.Meta().Name)
}

// 没有可用凭据时注册的是未认证适配器，而不是池：引擎"在列表里但没认证"和
// "这台引擎不存在"必须能分辨。
func TestBuildEngineRegistryRegistersUnauthenticatedEngineWithoutCredentials(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Shodan.Enabled = true
	cfg.Engines.Shodan.BaseURL = "https://shodan.example.test"

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("shodan")
	require.NoError(t, err)
	_, isPool := adapter.(*pool.Pool)
	assert.False(t, isPool)
	assert.False(t, adapter.IsAuthenticated())
}

// 空间搜索引擎只有 API Key 一条通道：没配 Key 的引擎不进凭据池。
func TestConfiguredCredentialRecordsOnlyBuildsAPIKeySlots(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Quake.APIKey = "quake-key"

	records := ConfiguredCredentialRecords(cfg)

	require.Len(t, records["quake"], 1)
	assert.Equal(t, "api_key", records["quake"][0].Method)
	assert.Equal(t, "quake#legacy", records["quake"][0].ID)
	assert.Equal(t, "quake-key", records["quake"][0].APIKey)
}

func TestConfiguredCredentialRecordsCarriesQuotaGroupAndAccount(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Hunter.APIKey = "legacy-key"
	cfg.Engines.Hunter.QuotaGroup = "org-legacy"
	cfg.Engines.Hunter.Credentials = []config.Credential{{APIKey: "listed", Account: "team-a", QuotaGroup: "org-a"}}

	records := ConfiguredCredentialRecords(cfg)

	require.Len(t, records["hunter"], 2)
	assert.Equal(t, "org-legacy", records["hunter"][0].QuotaGroup)
	assert.Equal(t, "team-a", records["hunter"][1].Account)
	assert.Equal(t, "org-a", records["hunter"][1].QuotaGroup)
}

// contextAwareAdapter 只在拿到未被取消的 context 时回答；如果配额查询走了
// context.Background()，它就会返回一个"没看到取消"的结果。
type contextAwareAdapter struct {
	ctxErr error
}

func (a *contextAwareAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true}
}

func (a *contextAwareAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "stub"}
}

func (a *contextAwareAdapter) Authenticate(context.Context) error { return nil }

func (a *contextAwareAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	return &engine.SearchResult{}, nil
}

func (a *contextAwareAdapter) GetQuota(ctx context.Context) (*engine.QuotaStatus, error) {
	a.ctxErr = ctx.Err()
	return &engine.QuotaStatus{Engine: "stub"}, nil
}

func (a *contextAwareAdapter) IsAuthenticated() bool { return true }
func (a *contextAwareAdapter) SetProxy(string)       {}

// 配额查询要用调用方的 context：请求被取消时上游调用也该停下，而不是拿着
// Background 继续跑。
func TestQuotaManagerAdapterUsesCallerContext(t *testing.T) {
	adapter := &contextAwareAdapter{}
	registry := engine.NewEngineRegistry()
	registry.Register("stub", adapter)
	manager := NewQuotaManagerAdapter(registry)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := manager.GetQuotaStatus(ctx, "stub")
	require.NoError(t, err)
	assert.True(t, errors.Is(adapter.ctxErr, context.Canceled),
		"配额查询没有拿到调用方的 context，实际看到的错误是 %v", adapter.ctxErr)
}

// 只有 API Key 一种凭据时，引擎注册成普通适配器，不带任何回退包装。
func TestBuildEngineRegistryBuildsPlainAdapterForSingleCredential(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Quake.Enabled = true
	cfg.Engines.Quake.APIKey = "quake-key"

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("quake")
	require.NoError(t, err)
	assert.True(t, adapter.IsAuthenticated())
}
