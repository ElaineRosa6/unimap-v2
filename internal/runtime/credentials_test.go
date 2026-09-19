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

// 只有 Cookie 时走 Cookie 通道，两者都有时以 api_key 为准——与本次改动前
// BuildEngineRegistry 的选择一致。
func TestConfiguredCredentialRecordsKeepsLegacyChannelChoice(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Hunter.Cookies = []config.Cookie{{Name: "sid", Value: "v", Domain: ".qianxin.com"}}
	cfg.Engines.Quake.APIKey = "quake-key"
	cfg.Engines.Quake.Cookies = []config.Cookie{{Name: "sid", Value: "v", Domain: ".360.cn"}}

	records := ConfiguredCredentialRecords(cfg)

	require.Len(t, records["hunter"], 1)
	assert.Equal(t, "cookie", records["hunter"][0].Method)
	assert.Equal(t, "hunter#legacy", records["hunter"][0].ID)

	require.Len(t, records["quake"], 1)
	assert.Equal(t, "api_key", records["quake"][0].Method, "有 api_key 时不该退回 Cookie 通道")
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

// API Key 与浏览器会话同时配上时，这台引擎注册成回退组合：先走 API 通道，
// 通道级失败后自动改用浏览器登录态。两条通道各自的状态要能读出来。
func TestBuildEngineRegistryWiresBrowserSessionAsAPIFallback(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "primary-key"
	cfg.Engines.Fofa.Email = "user@example.test"
	cfg.Engines.Fofa.Cookies = []config.Cookie{{Name: "fofa_token", Value: "session", Domain: ".fofa.info"}}

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	_, wired := adapter.(*engine.FallbackAdapter)
	require.True(t, wired, "API Key 与会话都配了就应该是回退组合，实际是 %T", adapter)

	reporter, ok := adapter.(engine.ChannelReporter)
	require.True(t, ok, "回退组合要能报通道状态")
	channels := reporter.Channels()
	require.Len(t, channels, 2)
	assert.Equal(t, engine.SourceAPI, channels[0].Source)
	assert.Equal(t, engine.SourceBrowser, channels[1].Source)
	assert.True(t, channels[0].Configured)
	assert.True(t, channels[1].Configured)
	assert.False(t, channels[1].SessionExpired, "还没被上游拒绝过时不该报登录态失效")
}

// 只有 Cookie 时它本来就是主通道，不该再包一层回退：同一条通道既当主又当回退
// 只会让 Source 说谎。
func TestBuildEngineRegistryDoesNotBuildFallbackFromTheSameChannel(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Hunter.Enabled = true
	cfg.Engines.Hunter.Cookies = []config.Cookie{{Name: "sid", Value: "v", Domain: ".qianxin.com"}}

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("hunter")
	require.NoError(t, err)
	_, wired := adapter.(*engine.FallbackAdapter)
	assert.False(t, wired, "只有会话凭据时它就是主通道，不需要回退包装")
	assert.True(t, adapter.IsAuthenticated())
}

// 会话没有配就不建回退壳：包一层不产生回退能力的壳只会让状态看起来比实际好。
func TestBuildEngineRegistrySkipsFallbackWithoutCookies(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Quake.Enabled = true
	cfg.Engines.Quake.APIKey = "quake-key"

	registry := BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("quake")
	require.NoError(t, err)
	_, wired := adapter.(*engine.FallbackAdapter)
	assert.False(t, wired)
}
