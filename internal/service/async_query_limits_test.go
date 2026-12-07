package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

// blockingService 造一个挂着一台会一直等到 ctx 结束的引擎的查询服务，用来把异步
// 任务的截止时间与容量上限拉到可以观测的时长。
func blockingService(t *testing.T, delay time.Duration) *service.V2QueryService {
	t.Helper()
	registry := engine.NewEngineRegistry()
	mock := newMockAdapter("mock", nil)
	mock.delay = delay
	registry.Register("mock", mock)
	return service.NewV2QueryService(registry)
}

func asyncRequest() service.QueryRequest {
	return service.QueryRequest{Queries: map[string]string{"mock": "app=nginx"}}
}

// waitTerminal 轮询到任务进入终态。异步任务的收场在另一个 goroutine 里，所以这里
// 只能等，不能假定它已经写完。
func waitTerminal(t *testing.T, manager *service.AsyncQueryManager, id string) *service.QueryTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if task, ok := manager.Get(id); ok && task.CompletedAt != nil {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach a terminal state in time", id)
	return nil
}

// TestAsyncQueryDefaultTimeoutComesFromConfiguration：调用方没给超时时，用
// system.async_query.timeout_seconds 配的那个值，不是写死的 5 分钟。配成 80 毫秒，
// 一台要睡 30 秒的引擎必须在 1 秒内收场并报 timed_out。
func TestAsyncQueryDefaultTimeoutComesFromConfiguration(t *testing.T) {
	svc := blockingService(t, 30*time.Second)
	manager := service.NewAsyncQueryManager(svc)
	manager.SetDefaultTimeout(80 * time.Millisecond)

	start := time.Now()
	task, err := manager.Start(asyncRequest(), 0)
	require.NoError(t, err)

	finished := waitTerminal(t, manager, task.ID)
	elapsed := time.Since(start)
	assert.Equal(t, service.TaskTimedOut, finished.Status)
	assert.Less(t, elapsed, time.Second, "实际用了 %v，说明默认超时没生效", elapsed)
}

// TestAsyncQueryExplicitTimeoutWins：调用方显式给了超时就不用配置的默认值。默认配成
// 80 毫秒，显式给 30 秒，任务在 250 毫秒时就不能已经收场。
func TestAsyncQueryExplicitTimeoutWins(t *testing.T) {
	svc := blockingService(t, 30*time.Second)
	manager := service.NewAsyncQueryManager(svc)
	manager.SetDefaultTimeout(80 * time.Millisecond)

	task, err := manager.Start(asyncRequest(), 30*time.Second)
	require.NoError(t, err)
	defer func() {
		if _, ok := manager.Cancel(task.ID); !ok {
			t.Error("cancel should report the task")
		}
	}()

	time.Sleep(250 * time.Millisecond)
	live, ok := manager.Get(task.ID)
	require.True(t, ok)
	assert.Nil(t, live.CompletedAt, "显式给的 30 秒还没到，任务不该收场")
}

// TestAsyncQueryMaxTasksComesFromConfiguration：任务容量是
// system.async_query.max_tasks 配的那个值。配成 1 时，一台在飞的任务就足以让下一个
// 请求被拒绝。
func TestAsyncQueryMaxTasksComesFromConfiguration(t *testing.T) {
	svc := blockingService(t, 30*time.Second)
	manager := service.NewAsyncQueryManager(svc)
	manager.SetMaxTasks(1)

	first, err := manager.Start(asyncRequest(), 30*time.Second)
	require.NoError(t, err)
	defer func() { _, _ = manager.Cancel(first.ID) }()

	_, err = manager.Start(asyncRequest(), 30*time.Second)
	require.Error(t, err, "容量只有 1，第二个任务必须被拒绝")
	assert.Contains(t, err.Error(), "capacity reached")
}

// TestAsyncQuerySettersNormalizeZero：0 与负值表示用内置默认值。容量归一成默认值后，
// 连开两个任务都不该被拒绝——否则"忘了配"会让异步查询直接不可用。
func TestAsyncQuerySettersNormalizeZero(t *testing.T) {
	svc := blockingService(t, 30*time.Second)
	manager := service.NewAsyncQueryManager(svc)
	manager.SetMaxTasks(0)
	manager.SetDefaultTimeout(-time.Second)

	first, err := manager.Start(asyncRequest(), 30*time.Second)
	require.NoError(t, err)
	defer func() { _, _ = manager.Cancel(first.ID) }()

	second, err := manager.Start(asyncRequest(), 30*time.Second)
	require.NoError(t, err, "0 表示默认容量 200，第二个任务必须能进")
	defer func() { _, _ = manager.Cancel(second.ID) }()

	live, ok := manager.Get(second.ID)
	require.True(t, ok)
	assert.Nil(t, live.CompletedAt, "归一后的默认超时是 5 分钟，任务不该已经收场")
}

// TestAsyncQueryDefaultTimeoutFallsBackToBuiltIn：没调 setter 时用内置的 5 分钟，
// 所以一台 200 毫秒的引擎照常跑完并给出成功结果。
func TestAsyncQueryDefaultTimeoutFallsBackToBuiltIn(t *testing.T) {
	svc := blockingService(t, 200*time.Millisecond)
	manager := service.NewAsyncQueryManager(svc)

	task, err := manager.Start(asyncRequest(), 0)
	require.NoError(t, err)

	finished := waitTerminal(t, manager, task.ID)
	assert.Equal(t, service.TaskSucceeded, finished.Status)
	require.NotNil(t, finished.Result)
	assert.Empty(t, finished.Result.Errors)
}
