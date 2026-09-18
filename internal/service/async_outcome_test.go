package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// taskStubAdapter 控制单台引擎答不答，用来驱动任务终态的映射。
type taskStubAdapter struct {
	name   string
	assets []*model.Asset
	err    error
	// block 让 Search 一直等到 context 结束：只有这样任务才真的会超时，
	// 否则一次微秒级的查询可能在截止时间的定时器触发前就返回了。
	block bool
}

func (a *taskStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: a.name, Enabled: true}
}

func (a *taskStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: a.name}
}

func (a *taskStubAdapter) Authenticate(context.Context) error { return nil }

func (a *taskStubAdapter) Search(ctx context.Context, _ string, _ engine.SearchOptions) (*engine.SearchResult, error) {
	if a.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if a.err != nil {
		return nil, a.err
	}
	result := &engine.SearchResult{Assets: a.assets}
	result.FinishPagination()
	return result, nil
}

func (a *taskStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: a.name}, nil
}

func (a *taskStubAdapter) IsAuthenticated() bool { return true }

func (a *taskStubAdapter) SetProxy(string) {}

func newTaskManager(adapters ...*taskStubAdapter) *AsyncQueryManager {
	registry := engine.NewEngineRegistry()
	for _, adapter := range adapters {
		registry.Register(adapter.name, adapter)
	}
	return NewAsyncQueryManager(NewV2QueryService(registry))
}

func waitForTerminalTask(t *testing.T, manager *AsyncQueryManager, id string) *QueryTask {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, ok := manager.Get(id)
		require.True(t, ok)
		if task.Status != TaskQueued && task.Status != TaskRunning {
			return task
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach a terminal state", id)
	return nil
}

// F6 回归：不存在的引擎曾经让任务读出 succeeded。没有任何引擎答话时任务必须
// 报 failed，并且保留这次运行已经拿到的逐引擎错误。
func TestFailedTaskKeepsTheEvidenceThatExplainsTheFailure(t *testing.T) {
	manager := newTaskManager()
	task, err := manager.Start(QueryRequest{Queries: map[string]string{"does-not-exist": "app=nginx"}}, 5*time.Second)
	require.NoError(t, err)

	finished := waitForTerminalTask(t, manager, task.ID)

	assert.Equal(t, TaskFailed, finished.Status)
	require.NotNil(t, finished.Result, "失败任务也必须保留结果，否则只剩一个空壳")
	assert.Equal(t, executor.OutcomeFailed, finished.Result.Outcome)
	require.NotEmpty(t, finished.Result.Errors)
	assert.Contains(t, finished.Result.Errors[0], "does-not-exist")
	require.NotEmpty(t, finished.Events)
	assert.Contains(t, finished.Events[len(finished.Events)-1].Message, string(TaskFailed))
}

func TestPartialTaskKeepsTheAssetsThatDidArrive(t *testing.T) {
	working := &taskStubAdapter{name: "working", assets: []*model.Asset{{IP: "192.0.2.10", Port: 443}}}
	broken := &taskStubAdapter{name: "broken", err: errors.New("upstream 503")}
	manager := newTaskManager(working, broken)

	task, err := manager.Start(QueryRequest{Queries: map[string]string{
		"working": "app=nginx",
		"broken":  "app=nginx",
	}}, 5*time.Second)
	require.NoError(t, err)

	finished := waitForTerminalTask(t, manager, task.ID)

	assert.Equal(t, TaskPartial, finished.Status)
	require.NotNil(t, finished.Result)
	assert.Equal(t, executor.OutcomePartial, finished.Result.Outcome)
	assert.Len(t, finished.Result.Assets, 1, "部分成功的资产不能因为一台引擎失败就丢掉")
	require.NotEmpty(t, finished.Result.Errors)
}

func TestSucceededTaskCoversAnAnsweredEmptyResult(t *testing.T) {
	manager := newTaskManager(&taskStubAdapter{name: "empty"})

	task, err := manager.Start(QueryRequest{Queries: map[string]string{"empty": "app=nginx"}}, 5*time.Second)
	require.NoError(t, err)

	finished := waitForTerminalTask(t, manager, task.ID)

	assert.Equal(t, TaskSucceeded, finished.Status)
	require.NotNil(t, finished.Result)
	assert.Empty(t, finished.Result.Assets)
	assert.Empty(t, finished.Result.Errors)
}

// 超时同样是一个终态，不是"没有结果"：结果与来源状态都要留下来。
func TestTimedOutTaskKeepsItsResultAndUsesTheOutcomeVocabulary(t *testing.T) {
	blocked := &taskStubAdapter{name: "blocked", block: true}
	manager := newTaskManager(blocked)

	task, err := manager.Start(QueryRequest{Queries: map[string]string{"blocked": "app=nginx"}}, 50*time.Millisecond)
	require.NoError(t, err)

	finished := waitForTerminalTask(t, manager, task.ID)

	assert.Equal(t, TaskTimedOut, finished.Status)
	require.NotNil(t, finished.Result)
	assert.Equal(t, executor.OutcomeTimedOut, finished.Result.Outcome)
}

func TestCanceledTaskKeepsItsResultAndUsesTheOutcomeVocabulary(t *testing.T) {
	manager := &AsyncQueryManager{service: NewV2QueryService(engine.NewEngineRegistry()), tasks: map[string]*QueryTask{}, maxTasks: 2}
	task := &QueryTask{ID: "task-canceled", Status: TaskQueued, CreatedAt: time.Now().UTC()}
	manager.tasks[task.ID] = task

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	manager.run(ctx, task.ID, QueryRequest{Queries: map[string]string{"does-not-exist": "app=nginx"}})

	assert.Equal(t, TaskCanceled, task.Status)
	require.NotNil(t, task.Result)
	assert.Equal(t, executor.OutcomeCanceled, task.Result.Outcome)
}

// 没有分类结果时宁可报 failed，也不把未知状态读成成功。
func TestTaskStatusForRefusesToCallAnUnknownOutcomeSuccess(t *testing.T) {
	tests := []struct {
		name    string
		outcome executor.Outcome
		want    QueryTaskStatus
	}{
		{"succeeded", executor.OutcomeSucceeded, TaskSucceeded},
		{"partial", executor.OutcomePartial, TaskPartial},
		{"failed", executor.OutcomeFailed, TaskFailed},
		{"canceled", executor.OutcomeCanceled, TaskCanceled},
		{"timed out", executor.OutcomeTimedOut, TaskTimedOut},
		{"unclassified", executor.Outcome(""), TaskFailed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, taskStatusFor(tc.outcome))
		})
	}
}
