package executor_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// flightCounter 记录"同时有几个引擎查询在飞"与历史峰值。执行器的并发上限只有在
// 真的拦住多余查询时才算生效，所以要观测峰值本身，而不是看它有没有返回。
type flightCounter struct {
	mu       sync.Mutex
	inFlight int
	peak     int
}

func (c *flightCounter) enter() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inFlight++
	if c.inFlight > c.peak {
		c.peak = c.inFlight
	}
}

func (c *flightCounter) leave() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inFlight--
}

func (c *flightCounter) peakInFlight() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peak
}

// blockingStubAdapter 的 Search 会停在那里直到放行，用来把"在飞"这件事拉长到
// 可以被观测的时长。
type blockingStubAdapter struct {
	counter *flightCounter
	release chan struct{}
}

func (blockingStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true, AuthMethod: engine.AuthMethodAPIKey}
}

func (blockingStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{}
}
func (blockingStubAdapter) Authenticate(context.Context) error { return nil }
func (blockingStubAdapter) IsAuthenticated() bool              { return true }
func (blockingStubAdapter) SetProxy(string)                    {}

func (blockingStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	// 额度未知照样能查：这里的桩不该因为"没报额度"被短路掉。
	return &engine.QuotaStatus{Engine: "stub", HasAPIKey: true, BalanceKnown: false}, nil
}

func (a blockingStubAdapter) Search(ctx context.Context, _ string, _ engine.SearchOptions) (*engine.SearchResult, error) {
	a.counter.enter()
	defer a.counter.leave()
	select {
	case <-a.release:
		return &engine.SearchResult{Assets: []*model.Asset{}}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// blockedExecutor 造一台引擎数为 engines 的执行器，每个引擎都挂同一个计数器与
// 同一个放行开关。
func blockedExecutor(t *testing.T, engines int, maxConcurrent int) (*executor.Executor, []executor.EngineQuery, *flightCounter, chan struct{}) {
	t.Helper()
	counter := &flightCounter{}
	release := make(chan struct{})
	registry := engine.NewEngineRegistry()
	queries := make([]executor.EngineQuery, 0, engines)
	for i := 0; i < engines; i++ {
		name := fmt.Sprintf("engine-%d", i)
		registry.Register(name, blockingStubAdapter{counter: counter, release: release})
		queries = append(queries, executor.EngineQuery{Engine: name, Query: "app=nginx"})
	}
	e := executor.NewExecutor(registry, processor.NewResultProcessor())
	e.SetMaxConcurrent(maxConcurrent)
	return e, queries, counter, release
}

func runQuery(t *testing.T, e *executor.Executor, ctx context.Context, queries []executor.EngineQuery) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = e.Execute(ctx, &executor.ExecuteRequest{
			Queries:   queries,
			Mode:      executor.ModePassive,
			MaxAssets: 10,
		})
	}()
	return done
}

// TestMaxConcurrentCapsInFlightEngineQueries 断言 system.max_concurrent 真的拦住了
// 多余的查询：6 台引擎、上限 2 时，同时在飞的峰值是 2。
func TestMaxConcurrentCapsInFlightEngineQueries(t *testing.T) {
	// Arrange
	const engines, limit = 6, 2
	e, queries, counter, release := blockedExecutor(t, engines, limit)

	// Act
	done := runQuery(t, e, context.Background(), queries)
	require.Eventually(t, func() bool { return counter.peakInFlight() >= limit }, 2*time.Second, 5*time.Millisecond,
		"至少要有一个查询真的在飞，否则下面的断言只是空跑")

	// 等一段固定时间再看：上限生效的话，这段时间里不会有第三个查询挤进来。
	time.Sleep(150 * time.Millisecond)
	limitHeldPeak := counter.peakInFlight()
	close(release)
	<-done

	// Assert
	assert.Equal(t, limit, limitHeldPeak, "超过上限的查询应当排队等待，而不是一起打上游")
	assert.Equal(t, limit, counter.peakInFlight(), "查询跑完后峰值不应变化")
}

// TestUnlimitedByDefault 守住默认行为：没有配置来源时（上限 <= 0）执行器不设卡，
// 一次综合查询仍然同时问所有引擎。
func TestUnlimitedByDefault(t *testing.T) {
	// Arrange
	const engines = 6
	e, queries, counter, release := blockedExecutor(t, engines, 0)

	// Act
	done := runQuery(t, e, context.Background(), queries)
	require.Eventually(t, func() bool { return counter.peakInFlight() >= engines }, 2*time.Second, 5*time.Millisecond,
		"不设上限时所有引擎应当一起出发")
	close(release)
	<-done

	// Assert
	assert.Equal(t, engines, counter.peakInFlight())
}

// TestWaitingQueryCarriesCancellationReason 守住排队时的取消路径：等不到名额的
// 查询要带着"为什么没跑"收场，而不是消失不见或返回一个空结果。
func TestWaitingQueryCarriesCancellationReason(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	e, queries, counter, _ := blockedExecutor(t, 3, 1)
	done := make(chan *executor.ExecuteResponse, 1)
	go func() {
		resp, _ := e.Execute(ctx, &executor.ExecuteRequest{
			Queries:   queries,
			Mode:      executor.ModePassive,
			MaxAssets: 10,
		})
		done <- resp
	}()
	require.Eventually(t, func() bool { return counter.peakInFlight() >= 1 }, 2*time.Second, 5*time.Millisecond)

	// Act
	cancel()
	resp := <-done

	// Assert
	require.NotNil(t, resp)
	joined := strings.Join(resp.Errors, "\n")
	assert.Contains(t, joined, "waiting for a free slot",
		"排队中被取消的查询要在错误里说清它没跑，而不是留下一个无法解释的空缺")
}
