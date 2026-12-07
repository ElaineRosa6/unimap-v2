package runtime_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
)

// TestConfiguredEngineHTTPOptions 守住"每台引擎一个 timeout"的映射。这张表和
// ConfiguredHTTPOptions 分开是故意的：UA 与重试是全进程一份，超时是每引擎一个值，
// 混在一份里就没法按引擎名取。
func TestConfiguredEngineHTTPOptions(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Timeout = 12
	cfg.Engines.Hunter.Timeout = 0 // 零值表示保留适配器内置默认，不进表
	cfg.Engines.Quake.Timeout = 7
	cfg.Censys.Timeout = 45

	options := skillruntime.ConfiguredEngineHTTPOptions(cfg)
	assert.Equal(t, engine.HTTPOptions{Timeout: 12 * time.Second}, options["fofa"])
	assert.Equal(t, engine.HTTPOptions{Timeout: 7 * time.Second}, options["quake"])
	assert.Equal(t, engine.HTTPOptions{Timeout: 45 * time.Second}, options["censys"])
	assert.NotContains(t, options, "hunter", "零值表示「用内置默认」，而不是一个 0 秒超时")
	assert.NotContains(t, options, "github", "GitHub 不是引擎适配器，它的超时在 BuildGitHubClient 里装配")

	assert.Empty(t, skillruntime.ConfiguredEngineHTTPOptions(nil))
}

// TestConfiguredEngineQPS 守住每台引擎的速率上限映射。取不到的引擎不限速，默认值
// 由配置层填，所以生产路径上不会出现"忘了配"。
func TestConfiguredEngineQPS(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.QPS = 2
	cfg.Engines.Shodan.QPS = 1
	cfg.DayDayMap.QPS = 5

	qps := skillruntime.ConfiguredEngineQPS(cfg)
	assert.Equal(t, 2, qps["fofa"])
	assert.Equal(t, 1, qps["shodan"])
	assert.Equal(t, 5, qps["daydaymap"])
	assert.NotContains(t, qps, "github")

	assert.Empty(t, skillruntime.ConfiguredEngineQPS(nil))
}

// slowEngineServer 起一台故意拖时间的上游，返回它见过的请求次数。查询里带
// Authenticate 之外的请求都会被抓到。计数用原子操作：客户端超时返回时处理器
// 可能还在睡，两边没有同步边。
func slowEngineServer(t *testing.T, delay time.Duration) (*httptest.Server, *int32) {
	t.Helper()
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requests, 1)
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// searchOnce 按执行层的方式走一次查询：先认证再搜索。超时是在 Search 那次请求上
// 观察到的。
func searchOnce(t *testing.T, adapter engine.EngineAdapter) error {
	t.Helper()
	if err := adapter.Authenticate(context.Background()); err != nil {
		return err
	}
	_, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, engine.SearchOptions{Page: 1, PageSize: 1})
	return err
}

// TestBuildEngineRegistryAppliesConfiguredTimeout 端到端钉住 engines.<name>.timeout：
// 配了 1 秒就必须在 1 秒左右放弃，而不是等到适配器内置的 30 秒。少了这一条，
// 配置面上那个 timeout 就是死的——7 个适配器各自写死 30 秒，谁也读不到它。
func TestBuildEngineRegistryAppliesConfiguredTimeout(t *testing.T) {
	server, requests := slowEngineServer(t, 2*time.Second)

	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.BaseURL = server.URL
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.Engines.Fofa.Timeout = 1

	adapter, err := skillruntime.BuildEngineRegistry(cfg).GetAdapter("fofa")
	require.NoError(t, err)

	start := time.Now()
	err = searchOnce(t, adapter)
	elapsed := time.Since(start)

	require.Error(t, err, "上游比配置的超时慢，这次查询必须失败")
	// 上界要能把"配置的 1 秒生效了"和"内置的 30 秒生效了"分开，所以留了余量：
	// 整包在 -race 下并行跑时机器负载能把一次 1 秒超时拖到几秒，贴着的 1.9 秒
	// 会把负载读成失败。30 秒那条路仍然过不了这道界。
	assert.Less(t, elapsed, 10*time.Second, "应该在配置的 1 秒附近放弃，而不是等到内置的 30 秒，实际用了 %v", elapsed)
	assert.Equal(t, int32(1), atomic.LoadInt32(requests), "认证不发起请求，只有搜索那一次")
}

// TestBuildEngineRegistryKeepsBuiltinTimeoutWhenUnset 是上面那条的对照：没配
// timeout 时保留适配器内置的 30 秒。配置里写 0 因此不是"立刻超时"。
func TestBuildEngineRegistryKeepsBuiltinTimeoutWhenUnset(t *testing.T) {
	server, requests := slowEngineServer(t, 200*time.Millisecond)

	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.BaseURL = server.URL
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.Engines.Fofa.Timeout = 0

	adapter, err := skillruntime.BuildEngineRegistry(cfg).GetAdapter("fofa")
	require.NoError(t, err)

	require.NoError(t, searchOnce(t, adapter), "200 毫秒的上游远在内置的 30 秒之内，应当成功")
	assert.Equal(t, int32(1), atomic.LoadInt32(requests))
}

// TestBuildEngineRegistryAppliesConfiguredQPS 端到端钉住 engines.<name>.qps：第二
// 次查询必须等配额，等不到就在调用方的截止内放弃。用一个很短的 context 来断言，
// 而不是比墙钟时长——50 毫秒内不放过它就是没限速。
func TestBuildEngineRegistryAppliesConfiguredQPS(t *testing.T) {
	server, requests := slowEngineServer(t, 10*time.Millisecond)

	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.BaseURL = server.URL
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.Engines.Fofa.QPS = 1

	adapter, err := skillruntime.BuildEngineRegistry(cfg).GetAdapter("fofa")
	require.NoError(t, err)

	require.NoError(t, searchOnce(t, adapter))
	assert.Equal(t, int32(1), atomic.LoadInt32(requests))

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	require.NoError(t, adapter.Authenticate(ctx))
	_, err = adapter.Search(ctx, `ip="127.0.0.1"`, engine.SearchOptions{Page: 1, PageSize: 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "send quota")
	assert.Equal(t, int32(1), atomic.LoadInt32(requests), "等配额的这一次不该打到上游")
}
