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
	limiter := newLimiter(1, time.Millisecond)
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
	limiter := newLimiter(1, 80*time.Millisecond)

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
	limiter := newLimiter(1, 10*time.Second)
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
	limiter := newLimiter(1, 100*time.Millisecond)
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
	limiter := newLimiter(0, 0)

	assert.Equal(t, DefaultMinInterval, limiter.intervalNow())
	assert.Equal(t, DefaultMaxConcurrent, cap(limiter.slots))
	assert.Equal(t, 1, DefaultMaxConcurrent, "默认串行：并发请求正是上游限流的诱因")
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
