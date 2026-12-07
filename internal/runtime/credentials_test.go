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

// 新增集成与老引擎共用同一条槽位解析：api_key 单值是列表第一项，列表按书写顺序
// 排在其后，槽位 id 与配置层、加密存储用同一套拼法。
func TestConfiguredCredentialRecordsResolvesEveryIntegrationSlotSyntax(t *testing.T) {
	cfg := &config.Config{}
	cfg.Censys.APIKey = "censys-pat"
	cfg.DayDayMap.APIKey = "primary"
	cfg.DayDayMap.Credentials = []config.Credential{{ID: "daydaymap#backup", APIKey: "backup"}}
	cfg.GitHub.APIKey = "primary-token"
	cfg.GitHub.Credentials = []config.Credential{{APIKey: "second-token", Account: "gh-cli"}}

	records := ConfiguredCredentialRecords(cfg)

	require.Len(t, records["censys"], 1)
	assert.Equal(t, "censys#legacy", records["censys"][0].ID)
	assert.Equal(t, "censys-pat", records["censys"][0].APIKey)
	assert.Equal(t, "api_key", records["censys"][0].Method)

	require.Len(t, records["daydaymap"], 2)
	assert.Equal(t, "daydaymap#legacy", records["daydaymap"][0].ID)
	assert.Equal(t, "daydaymap#backup", records["daydaymap"][1].ID)

	require.Len(t, records["github"], 2)
	assert.Equal(t, "github#legacy", records["github"][0].ID)
	assert.Equal(t, "github#0", records["github"][1].ID)
	assert.Equal(t, "gh-cli", records["github"][1].Account)
}

// 风鸟的槽位解析与空间搜索引擎同一处：主槽位在前，列表依次在后，空槽位丢掉。
func TestConfiguredFengniaoKeysResolvesSlots(t *testing.T) {
	cfg := &config.Config{}
	cfg.Fengniao.APIKey = "primary"
	cfg.Fengniao.Credentials = []config.Credential{
		{ID: "fengniao#second", APIKey: "second", Account: "team-a"},
		{APIKey: ""},
	}

	keys := ConfiguredFengniaoKeys(cfg)

	require.Len(t, keys, 2)
	assert.Equal(t, "fengniao#legacy", keys[0].ID)
	assert.Equal(t, "primary", keys[0].APIKey)
	assert.Equal(t, "fengniao#second", keys[1].ID)
	assert.Equal(t, "team-a", keys[1].Account)
}

// 每把凭据的状态要能在 CLI 侧被读到：池子把冷却原因和重试时间一起暴露出来。
func TestPoolExposesCredentialStates(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.BaseURL = "https://fofa.example.test"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.APIKey = "legacy-key"
	cfg.Engines.Fofa.Credentials = []config.Credential{{APIKey: "second-key", Email: "user@example.test", QuotaGroup: "org-a"}}

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	pooled, ok := adapter.(*pool.Pool)
	require.True(t, ok)

	states := pooled.CredentialStates()
	require.Len(t, states, 2)
	assert.Equal(t, "fofa#legacy", states[0].ID)
	assert.True(t, states[0].Usable, "没被拒绝过的槽位就是可用的")
	assert.Equal(t, "org-a", states[1].QuotaGroup)
}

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
