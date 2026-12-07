package runtime_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
)

// TestConfiguredCredPoolMaxAttempts 守住"一次逻辑操作最多试几把"的映射。零值与
// 缺失都回落内置默认：配置层 0 表示用默认值，这里不能把 0 当成"一次都不试"。
func TestConfiguredCredPoolMaxAttempts(t *testing.T) {
	cfg := &config.Config{}
	cfg.System.CredentialPool.MaxAttempts = 7
	assert.Equal(t, 7, skillruntime.ConfiguredCredPoolMaxAttempts(cfg))

	unset := &config.Config{}
	assert.Equal(t, pool.DefaultMaxAttempts, skillruntime.ConfiguredCredPoolMaxAttempts(unset))
	assert.Equal(t, pool.DefaultMaxAttempts, skillruntime.ConfiguredCredPoolMaxAttempts(nil))
}

// TestConfiguredCredPoolMemoryOptions 守住三种失败各自的冷却时长：秒变成 Duration，
// 没填的那一种留零值（credpool 会补内置默认），所以"只想调限流冷却"不会把另外两种
// 一起改成 0。
func TestConfiguredCredPoolMemoryOptions(t *testing.T) {
	cfg := &config.Config{}
	cfg.System.CredentialPool.RateLimitCooldownSeconds = 45
	cfg.System.CredentialPool.InvalidCooldownSeconds = 0 // 没填
	cfg.System.CredentialPool.QuotaCooldownSeconds = 900

	options := skillruntime.ConfiguredCredPoolMemoryOptions(cfg)
	assert.Equal(t, 45*time.Second, options.Cooldown)
	assert.Equal(t, time.Duration(0), options.InvalidCooldown)
	assert.Equal(t, 900*time.Second, options.QuotaCooldown)

	assert.Equal(t, pool.MemoryOptions{}, skillruntime.ConfiguredCredPoolMemoryOptions(nil))
}

// TestBuildEngineRegistryHonoursConfiguredCooldowns 端到端证明 system.credential_pool
// 真的管到了凭据池：上游一律 401，冷却就必须落在配置的那个时长上。少了这条接线，
// 30 秒 / 10 分钟 / 5 分钟这三个写死的值没有任何地方能改。
func TestBuildEngineRegistryHonoursConfiguredCooldowns(t *testing.T) {
	const (
		configuredCooldown = 120 * time.Second
		configuredAttempts = 1
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.BaseURL = server.URL
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.Engines.Fofa.Email = "analyst@example.test"
	cfg.System.CredentialPool.InvalidCooldownSeconds = int(configuredCooldown / time.Second)
	cfg.System.CredentialPool.MaxAttempts = configuredAttempts

	adapter, err := skillruntime.BuildEngineRegistry(cfg).GetAdapter("fofa")
	require.NoError(t, err)
	pooled, ok := adapter.(*pool.Pool)
	require.True(t, ok, "有凭据的引擎必须注册成池，否则冷却无从记起")

	require.NoError(t, pooled.Authenticate(context.Background()))
	_, err = pooled.Search(context.Background(), `ip="127.0.0.1"`, engine.SearchOptions{Page: 1, PageSize: 1})
	require.Error(t, err, "上游 401，这次查询必须失败")

	states := pooled.CredentialStates()
	require.Len(t, states, 1)
	assert.True(t, states[0].Blocked, "被上游否定的凭据要进冷却")
	assert.Equal(t, engine.FailureInvalidCredential, states[0].Kind)
	remaining := time.Until(states[0].RetryAfter)
	assert.Greater(t, remaining, configuredCooldown-time.Minute,
		"冷却应当接近配置的 %v，实际只剩 %v", configuredCooldown, remaining)
	assert.LessOrEqual(t, remaining, configuredCooldown)
}

// newTestCredentialManager 按 web 服务器装配时的方式建一个凭据管理器：同一份配置
// 走同一批 Configured* 函数，测试里的"生产路径"因此和真实启动一致。
func newTestCredentialManager(t *testing.T, registry *engine.EngineRegistry, cfg *config.Config) *credentials.Manager {
	t.Helper()
	dir := t.TempDir()
	manager, err := credentials.NewManager(
		credentials.NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key")),
		registry,
		credentials.Config{
			HTTPOptions:       skillruntime.ConfiguredHTTPOptions(cfg),
			EngineHTTPOptions: skillruntime.ConfiguredEngineHTTPOptions(cfg),
			EngineQPS:         skillruntime.ConfiguredEngineQPS(cfg),
			MaxAttempts:       skillruntime.ConfiguredCredPoolMaxAttempts(cfg),
			MemoryOptions:     skillruntime.ConfiguredCredPoolMemoryOptions(cfg),
			BaseURLs:          skillruntime.ConfiguredBaseURLs(cfg),
			BaseRecords:       skillruntime.ConfiguredCredentialRecords(cfg),
		},
	)
	require.NoError(t, err)
	return manager
}

// TestCredentialManagerReusesPoolMemoryAcrossHotSwap 守住热更新路径：凭据池重建时
// 不能把"哪把 Key 刚被拒绝"和"要冷却多久"一起忘掉。冷却时长是记在记忆对象里的，
// 所以记忆必须跨池版本留着——新建一份就等于把配置的冷却时长换回内置默认。
func TestCredentialManagerReusesPoolMemoryAcrossHotSwap(t *testing.T) {
	// Arrange
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "first-key"
	cfg.Engines.Fofa.Email = "analyst@example.test"
	cfg.System.CredentialPool.InvalidCooldownSeconds = 240

	registry := skillruntime.BuildEngineRegistry(cfg)
	before, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	beforePool, ok := before.(*pool.Pool)
	require.True(t, ok, "配了凭据的引擎应当注册成池")

	manager := newTestCredentialManager(t, registry, cfg)
	defer manager.Close()

	// Act：换一把 Key 会重建池
	require.NoError(t, manager.SetAPIKey(context.Background(), "fofa", "second-key", "analyst@example.test"))

	// Assert
	after, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	afterPool, ok := after.(*pool.Pool)
	require.True(t, ok, "换 Key 之后必须还是池")
	assert.Same(t, beforePool.Memory(), afterPool.Memory(), "热更新换的是池对象，记忆必须留下")
}
