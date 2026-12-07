package runtime_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
)

// TestConfiguredHTTPOptions 守住 system.* 到引擎 HTTP 选项的映射，含"没配置时用
// 内置 UA"这一条。
func TestConfiguredHTTPOptions(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want engine.HTTPOptions
	}{
		{
			name: "no configuration falls back to the built-in user agent",
			cfg:  nil,
			want: engine.HTTPOptions{UserAgent: engine.DefaultUserAgent},
		},
		{
			name: "configured values are passed through",
			cfg:  configuredConfig(4, 2, "unimap-lab/0.1"),
			want: engine.HTTPOptions{UserAgent: "unimap-lab/0.1", RetryAttempts: 2},
		},
		{
			// 退避没配时两个字段必须是零值，让 engine 包用自己的默认值。这里填成
			// 0 而不是默认毫秒数，是为了和"配了 0"区分不开也没关系——两者语义相同。
			name: "unset retry backoff stays zero",
			cfg:  configuredConfigWithBackoff(4, 2, "unimap-lab/0.1", 0, 0),
			want: engine.HTTPOptions{UserAgent: "unimap-lab/0.1", RetryAttempts: 2},
		},
		{
			name: "configured retry backoff is converted to durations",
			cfg:  configuredConfigWithBackoff(4, 2, "unimap-lab/0.1", 250, 3000),
			want: engine.HTTPOptions{
				UserAgent:        "unimap-lab/0.1",
				RetryAttempts:    2,
				RetryWaitTime:    250 * time.Millisecond,
				RetryMaxWaitTime: 3 * time.Second,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, skillruntime.ConfiguredHTTPOptions(tc.cfg))
		})
	}
}

// configuredConfig 造一份只填了 system.* 的配置。字段逐个赋值而不是写结构体字面量：
// Config 的各段都是匿名结构体，跨包只能这么填。
func configuredConfig(maxConcurrent, retryAttempts int, userAgent string) *config.Config {
	return configuredConfigWithBackoff(maxConcurrent, retryAttempts, userAgent, 0, 0)
}

// configuredConfigWithBackoff 是 configuredConfig 的完整形式，多带重试退避两项。
func configuredConfigWithBackoff(maxConcurrent, retryAttempts int, userAgent string, waitMS, maxWaitMS int) *config.Config {
	cfg := &config.Config{}
	cfg.System.MaxConcurrent = maxConcurrent
	cfg.System.RetryAttempts = retryAttempts
	cfg.System.UserAgent = userAgent
	cfg.System.RetryWaitMS = waitMS
	cfg.System.RetryMaxWaitMS = maxWaitMS
	return cfg
}

// TestBuildEngineRegistrySendsConfiguredUserAgent 端到端钉住装配点：注册表建出来的
// 引擎（这里是池子化的一台，配置里给了凭据就必然走池）真的把 system.user_agent
// 发到了上游。只测各层"实现了接口"的话，装配点漏掉一行也发现不了。
func TestBuildEngineRegistrySendsConfiguredUserAgent(t *testing.T) {
	// Arrange
	var (
		mu  sync.Mutex
		got string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.Header.Get("User-Agent")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
	}))
	defer server.Close()

	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.BaseURL = server.URL
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.System.UserAgent = "unimap-e2e/3.0"

	registry := skillruntime.BuildEngineRegistry(cfg)
	adapter, err := registry.GetAdapter("fofa")
	require.NoError(t, err)

	// Act
	require.NoError(t, adapter.Authenticate(context.Background()))
	_, err = adapter.Search(context.Background(), `ip="127.0.0.1"`, engine.SearchOptions{Page: 1, PageSize: 1})
	require.NoError(t, err)

	// Assert
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "unimap-e2e/3.0", got)
}

// TestConfiguredModeTimeouts 守住 system.mode_timeouts 到执行器的映射：秒变成
// Duration，没配的那几种模式不进表——执行器对缺失的一项用内置默认，所以"只调
// aggressive"不会顺带把另外三种改成 0。
func TestConfiguredModeTimeouts(t *testing.T) {
	cfg := &config.Config{}
	cfg.System.ModeTimeouts.Passive = 0 // 没配：不进表
	cfg.System.ModeTimeouts.Active = 90
	cfg.System.ModeTimeouts.Aggressive = 600
	cfg.System.ModeTimeouts.Stealth = 15

	timeouts := skillruntime.ConfiguredModeTimeouts(cfg)
	assert.NotContains(t, timeouts, executor.ModePassive)
	assert.Equal(t, 90*time.Second, timeouts[executor.ModeActive])
	assert.Equal(t, 600*time.Second, timeouts[executor.ModeAggressive])
	assert.Equal(t, 15*time.Second, timeouts[executor.ModeStealth])

	assert.Empty(t, skillruntime.ConfiguredModeTimeouts(nil))
}

// slowStubAdapter 的 Search 睡一段固定时间，用来把"整轮超时有没有生效"拉长到可以
// 观测的时长。
type slowStubAdapter struct {
	delay time.Duration
}

func (slowStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true, AuthMethod: engine.AuthMethodAPIKey}
}

func (slowStubAdapter) Capabilities() engine.EngineCapabilities { return engine.EngineCapabilities{} }
func (slowStubAdapter) Authenticate(context.Context) error      { return nil }
func (slowStubAdapter) IsAuthenticated() bool                   { return true }
func (slowStubAdapter) SetProxy(string)                         {}
func (slowStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "stub", HasAPIKey: true, BalanceKnown: false}, nil
}

func (a slowStubAdapter) Search(ctx context.Context, _ string, _ engine.SearchOptions) (*engine.SearchResult, error) {
	select {
	case <-time.After(a.delay):
		return &engine.SearchResult{Assets: []*model.Asset{}}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// slowEngineService 造一个挂着慢引擎的查询服务，跑一次 passive 查询。
func slowEngineService(t *testing.T, cfg *config.Config, delay time.Duration) *service.V2QueryService {
	t.Helper()
	registry := engine.NewEngineRegistry()
	registry.Register("stub", slowStubAdapter{delay: delay})
	svc := service.NewV2QueryService(registry)
	skillruntime.ApplySystemOptions(cfg, svc)
	return svc
}

func runPassive(t *testing.T, svc *service.V2QueryService) *service.QueryResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := svc.Execute(ctx, service.QueryRequest{
		Queries: map[string]string{"stub": "app=nginx"},
		Mode:    executor.ModePassive,
	})
	require.NoError(t, err)
	return resp
}

// TestApplySystemOptionsReachesModeTimeouts 端到端证明 system.mode_timeouts 管到了
// 执行器：配了 1 秒，一台要睡 3 秒的引擎必须在 1 秒左右收场并报 timed_out。少了
// 这条接线，四个模式各自写死的 60/120/300/30 秒没有任何地方能改。
func TestApplySystemOptionsReachesModeTimeouts(t *testing.T) {
	// Arrange
	cfg := &config.Config{}
	cfg.System.ModeTimeouts.Passive = 1
	svc := slowEngineService(t, cfg, 3*time.Second)

	// Act
	start := time.Now()
	resp := runPassive(t, svc)
	elapsed := time.Since(start)

	// Assert
	assert.Equal(t, executor.OutcomeTimedOut, resp.Outcome)
	assert.Less(t, elapsed, 2500*time.Millisecond, "实际用了 %v，说明超时没生效", elapsed)
}

// TestApplySystemOptionsKeepsDefaultModeTimeout 是对照：没配 mode_timeouts 时用内置
// 默认（passive 60 秒），所以一台 200 毫秒的引擎照常跑完。
func TestApplySystemOptionsKeepsDefaultModeTimeout(t *testing.T) {
	// Arrange
	svc := slowEngineService(t, &config.Config{}, 200*time.Millisecond)

	// Act
	resp := runPassive(t, svc)

	// Assert
	assert.Equal(t, executor.OutcomeSucceeded, resp.Outcome)
}

// countingStubAdapter 立刻返回空结果，并记下被问了多少次——缓存有没有命中只能这样
// 观测：命中了上游就不会再被问一次。
type countingStubAdapter struct {
	calls int32
}

func (a *countingStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true, AuthMethod: engine.AuthMethodAPIKey}
}

func (*countingStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{}
}
func (*countingStubAdapter) Authenticate(context.Context) error { return nil }
func (*countingStubAdapter) IsAuthenticated() bool              { return true }
func (*countingStubAdapter) SetProxy(string)                    {}
func (*countingStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "stub", HasAPIKey: true, BalanceKnown: false}, nil
}

func (a *countingStubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	atomic.AddInt32(&a.calls, 1)
	return &engine.SearchResult{Assets: []*model.Asset{}}, nil
}

func (a *countingStubAdapter) callCount() int { return int(atomic.LoadInt32(&a.calls)) }

// TestConfiguredAsyncQueryLimits 守住 system.async_query 到任务管理器的映射，含
// "没配时用内置默认值"这一条。少了默认值兜底，漏配这两个字段会让异步查询要么不可用、
// 要么无限期挂着。
func TestConfiguredAsyncQueryLimits(t *testing.T) {
	cfg := &config.Config{}
	cfg.System.AsyncQuery.MaxTasks = 7
	cfg.System.AsyncQuery.TimeoutSeconds = 42
	assert.Equal(t, 7, skillruntime.ConfiguredAsyncQueryMaxTasks(cfg))
	assert.Equal(t, 42*time.Second, skillruntime.ConfiguredAsyncQueryTimeout(cfg))

	assert.Equal(t, service.DefaultAsyncQueryMaxTasks, skillruntime.ConfiguredAsyncQueryMaxTasks(nil))
	assert.Equal(t, service.DefaultAsyncQueryTimeout, skillruntime.ConfiguredAsyncQueryTimeout(nil))

	zero := &config.Config{}
	assert.Equal(t, service.DefaultAsyncQueryMaxTasks, skillruntime.ConfiguredAsyncQueryMaxTasks(zero))
	assert.Equal(t, service.DefaultAsyncQueryTimeout, skillruntime.ConfiguredAsyncQueryTimeout(zero))
}

// TestApplySystemOptionsReachesQueryCache 端到端证明 system.query_cache 两个字段都管到
// 了查询服务：容量配 2，第三条就把整表冲掉，第一条再问一次必须重新打上游；TTL 配 1 秒，
// 过期之后同一条查询也要重新打上游。只接一个字段的话，另一个就还是写死的值。
func TestApplySystemOptionsReachesQueryCache(t *testing.T) {
	// Arrange
	cfg := &config.Config{}
	cfg.System.QueryCache.MaxEntries = 2
	cfg.System.QueryCache.TTLSeconds = 1
	registry := engine.NewEngineRegistry()
	stub := &countingStubAdapter{}
	registry.Register("stub", stub)
	svc := service.NewV2QueryService(registry)
	skillruntime.ApplySystemOptions(cfg, svc)

	run := func(query string) {
		t.Helper()
		_, err := svc.Execute(context.Background(), service.QueryRequest{
			Queries: map[string]string{"stub": query},
			Mode:    executor.ModePassive,
		})
		require.NoError(t, err)
	}

	// Act：三条不同语法把缓存填满并冲掉第一条。
	run("app=nginx")
	run("app=redis")
	run("app=mysql")
	require.Equal(t, 3, stub.callCount())

	// Assert：容量上限是配置给的 2，第一条已被冲掉。
	run("app=nginx")
	assert.Equal(t, 4, stub.callCount(), "容量只有 2，第一条必须重新问上游")

	// Assert：TTL 是配置给的 1 秒，过期之后同一条也要重新问上游。
	time.Sleep(1100 * time.Millisecond)
	run("app=mysql")
	assert.Equal(t, 5, stub.callCount(), "过了配置的 TTL，必须重新问上游")
}

// TestConfiguredVerifierOptions 守住配置里的 verifier 段到验证器选项的映射：秒与
// 毫秒翻成 Duration，没配的项留零值（验证器对零值的解释是"用内置默认值"）。
func TestConfiguredVerifierOptions(t *testing.T) {
	cfg := &config.Config{}
	cfg.Verifier.ConnectTimeoutSeconds = 8
	cfg.Verifier.ReadTimeoutSeconds = 2
	cfg.Verifier.Concurrency = 20
	cfg.Verifier.RateLimitMS = 50

	opts := skillruntime.ConfiguredVerifierOptions(cfg)
	assert.Equal(t, 8*time.Second, opts.ConnectTimeout)
	assert.Equal(t, 2*time.Second, opts.ReadTimeout)
	assert.Equal(t, 20, opts.Concurrency)
	assert.Equal(t, 50*time.Millisecond, opts.RateLimit)

	assert.Equal(t, verifier.Options{}, skillruntime.ConfiguredVerifierOptions(nil))
	assert.Equal(t, verifier.Options{}, skillruntime.ConfiguredVerifierOptions(&config.Config{}))
}

// TestApplySystemOptionsReachesVerifierOptions 端到端证明 verifier 段管到了执行器
// 内置的验证器。少了这一行，主动模式的探测参数永远停在写死的默认值上。
func TestApplySystemOptionsReachesVerifierOptions(t *testing.T) {
	cfg := &config.Config{}
	cfg.Verifier.ConnectTimeoutSeconds = 6
	cfg.Verifier.ReadTimeoutSeconds = 1
	cfg.Verifier.Concurrency = 13
	cfg.Verifier.RateLimitMS = 25

	registry := engine.NewEngineRegistry()
	svc := service.NewV2QueryService(registry)
	skillruntime.ApplySystemOptions(cfg, svc)

	portVerifier := svc.Executor().Verifier()
	require.NotNil(t, portVerifier)
	assert.Equal(t, 6*time.Second, portVerifier.ConnectTimeout)
	assert.Equal(t, time.Second, portVerifier.ReadTimeout)
	assert.Equal(t, 13, portVerifier.Concurrency)
	assert.Equal(t, 25*time.Millisecond, portVerifier.RateLimit)
}

// TestBuildReachabilityProberAppliesConfiguredLimits：reachability 段的三个旋钮必须
// 装到探测器上，并且从 Limits() 读出来——技能描述与 API 的越限校验都按它说话。
func TestBuildReachabilityProberAppliesConfiguredLimits(t *testing.T) {
	cfg := &config.Config{}
	cfg.Reachability.TimeoutSeconds = 3
	cfg.Reachability.Concurrency = 2
	cfg.Reachability.MaxDomains = 5

	limits := skillruntime.BuildReachabilityProber(cfg).Limits()
	assert.Equal(t, 3*time.Second, limits.Timeout)
	assert.Equal(t, 2, limits.Concurrency)
	assert.Equal(t, 5, limits.MaxDomains)

	defaults := skillruntime.BuildReachabilityProber(&config.Config{}).Limits()
	assert.Equal(t, reachability.DefaultTimeout, defaults.Timeout)
	assert.Equal(t, reachability.DefaultConcurrency, defaults.Concurrency)
	assert.Equal(t, reachability.MaxDomains, defaults.MaxDomains)
}
