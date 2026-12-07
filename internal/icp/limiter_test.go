package icp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimiterCapsConcurrency(t *testing.T) {
	limiter := newLimiter(1, time.Millisecond, 0, 0)
	release, err := limiter.begin(context.Background())
	require.NoError(t, err)

	acquired := make(chan struct{})
	go func() {
		second, err := limiter.begin(context.Background())
		if err == nil {
			close(acquired)
			second()
		}
	}()

	select {
	case <-acquired:
		t.Fatal("并发上限为 1 时，第二个请求不该在第一个释放前拿到槽位")
	case <-time.After(50 * time.Millisecond):
	}

	release()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("第一个请求释放后，第二个请求应该能继续")
	}
}

// 最小的“发车”间隔是防限流的核心：上游被限流时返回的空结果和“确实没有备案”
// 无法区分，所以宁可让请求排队。
func TestLimiterEnforcesMinIntervalBetweenRequests(t *testing.T) {
	limiter := newLimiter(1, 80*time.Millisecond, 0, 0)

	first, err := limiter.begin(context.Background())
	require.NoError(t, err)
	first()

	start := time.Now()
	second, err := limiter.begin(context.Background())
	require.NoError(t, err)
	second()

	assert.GreaterOrEqual(t, time.Since(start), 60*time.Millisecond,
		"两次请求之间要等满最小间隔，实际等待 %v", time.Since(start))
}

func TestLimiterCancellationDoesNotWaitOrHoldSlot(t *testing.T) {
	limiter := newLimiter(1, 10*time.Second, 0, 0)
	release, err := limiter.begin(context.Background())
	require.NoError(t, err)
	release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	_, err = limiter.begin(ctx)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled))
	assert.Less(t, time.Since(start), time.Second, "取消后不该继续等间隔")
	assert.Equal(t, 0, len(limiter.slots), "取消不应该占住并发槽位")
}

func TestLimiterBackoffGrowsAfterThrottlingAndRelaxesAfterSuccess(t *testing.T) {
	limiter := newLimiter(1, 100*time.Millisecond, 0, 0)
	require.Equal(t, 100*time.Millisecond, limiter.intervalNow())

	limiter.penalize()
	assert.Equal(t, 200*time.Millisecond, limiter.intervalNow())
	limiter.penalize()
	assert.Equal(t, 400*time.Millisecond, limiter.intervalNow())

	limiter.relax()
	assert.Equal(t, 200*time.Millisecond, limiter.intervalNow())
	limiter.relax()
	limiter.relax()
	assert.Equal(t, 100*time.Millisecond, limiter.intervalNow(), "回落不该低于配置的基准间隔")

	for i := 0; i < 20; i++ {
		limiter.penalize()
	}
	assert.Equal(t, MaxBackoffInterval, limiter.intervalNow(), "退避有上限，不会无限翻倍")
}

func TestLimiterFallsBackToConservativeDefaults(t *testing.T) {
	limiter := newLimiter(0, 0, 0, 0)

	assert.Equal(t, DefaultMinInterval, limiter.intervalNow())
	assert.Equal(t, DefaultMaxConcurrent, cap(limiter.slots))
	assert.Equal(t, 1, DefaultMaxConcurrent, "默认串行：并发请求正是上游限流的诱因")
	assert.Equal(t, DefaultMaxPerMinute, limiter.rateLimitNow())
	assert.Equal(t, 20, DefaultMaxPerMinute, "一分钟内发往上游的请求数上限")
}

// 客户端层面：同一客户端上的多个类型请求按最小间隔排队，而不是一起打出去。
func TestClientThrottlesUpstreamRequestsAcrossTypes(t *testing.T) {
	var mu sync.Mutex
	var stamps []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		stamps = append(stamps, time.Now())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(okBody))
	}))
	defer server.Close()

	client := NewClient(Config{Enabled: true, BaseURL: server.URL, MinIntervalMS: 80})
	_, err := client.Search(context.Background(), "example.com", []string{"web", "app"}, 1, 1)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, stamps, 2)
	gap := stamps[0].Sub(stamps[1]).Abs()
	assert.GreaterOrEqual(t, gap, 60*time.Millisecond,
		"两个类型之间要等满最小间隔，实际间隔 %v", gap)
}

// 限流只调节奏，不改“一种类型失败不影响其他类型”的契约。
func TestRateLimitedTypeStillLetsSiblingTypesAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/bweb") {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"code":429,"message":"请求过于频繁，请稍后再试"}`))
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer server.Close()

	client := NewClient(Config{Enabled: true, BaseURL: server.URL, MinIntervalMS: 1})
	result, err := client.Search(context.Background(), "example.com", []string{"web", "bweb"}, 1, 1)
	require.NoError(t, err, "单个类型被限流不该让整次查询失败")

	require.Len(t, result.Groups, 2)
	assert.Equal(t, OutcomeRateLimited, result.Groups[1].Outcome)
	assert.NotEmpty(t, result.Groups[1].Error)
	assert.Empty(t, result.Groups[0].Error, "被限流的类型不该拖累没被限流的类型")
	assert.Equal(t, 2, result.Total, "失败的类型不计入总数，成功的仍然计入")
}

// 退避天花板可配：icp.max_backoff_ms 配 120 毫秒时，间隔翻倍到 120 毫秒就必须
// 停住，不能继续翻到内置默认的 30 秒那个量级。这里用真实调用路径（上游返回 429）
// 触发退避，而不是直接调用 penalize——否则配置到限流器之间断掉也发现不了。
func TestClientBackoffCeilingComesFromConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":429,"message":"请求过于频繁，请稍后再试"}`))
	}))
	defer server.Close()

	client := NewClient(Config{Enabled: true, BaseURL: server.URL, MinIntervalMS: 50, MaxBackoffMS: 120})
	require.Equal(t, 50*time.Millisecond, client.limiter.intervalNow())

	_, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 1)
	require.NoError(t, err)
	assert.Equal(t, 100*time.Millisecond, client.limiter.intervalNow(), "第一次翻倍还在天花板之内")

	_, err = client.Search(context.Background(), "example.com", []string{"web"}, 1, 1)
	require.NoError(t, err)
	assert.Equal(t, 120*time.Millisecond, client.limiter.intervalNow(),
		"再翻一次就该撞到配置的 120 毫秒天花板，而不是继续翻倍")
}

// 没配 max_backoff_ms 时用内置默认值（30 秒）：配 0 的含义不是"退避到最小间隔
// 就停"，那会让限流后的慢启动失效。
func TestClientBackoffCeilingFallsBackToBuiltinDefault(t *testing.T) {
	limiter := newLimiter(1, 50*time.Millisecond, 0, 0)
	assert.Equal(t, MaxBackoffInterval, limiter.maxInterval,
		"0 表示用内置默认值，不是把天花板压到最小间隔")
}

// 比最小间隔还小的天花板会被抬到最小间隔，但只在显式配了值的时候。
func TestBackoffCeilingBelowMinIntervalIsRaised(t *testing.T) {
	limiter := newLimiter(1, 200*time.Millisecond, 0, 20*time.Millisecond)
	assert.Equal(t, 200*time.Millisecond, limiter.maxInterval,
		"显式配了更小的天花板时抬到最小间隔，否则退避不起作用")
}

// 退避要接在真实调用路径上，而不只是单元测试里直接调用 penalize：全部类型都被
// 限流时没有成功回调来回落间隔，结果必须是确定的。
func TestClientBacksOffAfterUpstreamRateLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":429,"message":"请求过于频繁，请稍后再试"}`))
	}))
	defer server.Close()

	client := NewClient(Config{Enabled: true, BaseURL: server.URL, MinIntervalMS: 50})
	require.Equal(t, 50*time.Millisecond, client.limiter.intervalNow())

	_, err := client.Search(context.Background(), "example.com", []string{"web"}, 1, 1)
	require.NoError(t, err)

	assert.Equal(t, 100*time.Millisecond, client.limiter.intervalNow(),
		"上游限流后间隔要翻倍，下一次请求更慢")
}

// 最小间隔管不住"一分钟一共打几次"：枚举一个主体的备案列表可能上百次请求，所以
// 还要有一道与间隔无关的滑动窗口上限。这里把窗口调小验算法，逻辑与 60 秒一致。
func TestLimiterCapsRequestsPerWindow(t *testing.T) {
	limiter := newLimiter(1, time.Millisecond, 3, 0)
	limiter.window = 200 * time.Millisecond

	for i := 0; i < 3; i++ {
		release, err := limiter.begin(context.Background())
		require.NoError(t, err)
		release()
	}
	require.Equal(t, 3, limiter.departuresInWindow())

	start := time.Now()
	fourth, err := limiter.begin(context.Background())
	require.NoError(t, err)
	fourth()
	elapsed := time.Since(start)

	assert.GreaterOrEqual(t, elapsed, 150*time.Millisecond,
		"窗口排满后，第 4 次请求要等到最早那趟滑出窗口，实际等待 %v", elapsed)
}

// 窗口是滑动的，不是按整分钟清零的计数器：最早那趟滑出去，配额就回来了。
func TestLimiterWindowSlidesInsteadOfResettingOnTheMinute(t *testing.T) {
	limiter := newLimiter(1, time.Millisecond, 2, 0)
	limiter.window = 120 * time.Millisecond

	for i := 0; i < 2; i++ {
		release, err := limiter.begin(context.Background())
		require.NoError(t, err)
		release()
	}
	require.Equal(t, 2, limiter.departuresInWindow())

	time.Sleep(150 * time.Millisecond)
	assert.Equal(t, 0, limiter.departuresInWindow(), "滑出窗口的记录不再占配额")

	start := time.Now()
	third, err := limiter.begin(context.Background())
	require.NoError(t, err)
	third()
	assert.Less(t, time.Since(start), 100*time.Millisecond, "窗口里有余量时不该再等")
}

// 配置里的每分钟上限要接到真实调用路径上，不只是 limiter 里有个字段。
func TestClientTakesThePerMinuteCapFromConfig(t *testing.T) {
	client := NewClient(Config{Enabled: true, BaseURL: "http://127.0.0.1:1", MaxPerMinute: 7})
	assert.Equal(t, 7, client.limiter.rateLimitNow())

	fallback := NewClient(Config{Enabled: true, BaseURL: "http://127.0.0.1:1"})
	assert.Equal(t, DefaultMaxPerMinute, fallback.limiter.rateLimitNow())
}
