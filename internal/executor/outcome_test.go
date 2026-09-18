package executor_test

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
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// outcomeStubAdapter 让测试精确控制一台引擎"答了"还是"没答"：outcome 的输入
// 是逐引擎证据，不是 Execute 的 Go error。
type outcomeStubAdapter struct {
	name   string
	assets []*model.Asset
	err    error
}

func (a *outcomeStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: a.name, Enabled: true}
}

func (a *outcomeStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: a.name}
}

func (a *outcomeStubAdapter) Authenticate(context.Context) error { return nil }

func (a *outcomeStubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	if a.err != nil {
		return nil, a.err
	}
	result := &engine.SearchResult{Assets: a.assets}
	result.FinishPagination()
	return result, nil
}

func (a *outcomeStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: a.name}, nil
}

func (a *outcomeStubAdapter) IsAuthenticated() bool { return true }

func (a *outcomeStubAdapter) SetProxy(string) {}

// newOutcomeExecutor 只注册真正存在的引擎；未注册的名字就是"引擎不存在"。
func newOutcomeExecutor(adapters ...*outcomeStubAdapter) *executor.Executor {
	registry := engine.NewEngineRegistry()
	for _, adapter := range adapters {
		registry.Register(adapter.name, adapter)
	}
	return executor.NewExecutor(registry, processor.NewResultProcessor())
}

func executeOutcome(t *testing.T, ctx context.Context, exec *executor.Executor, engines ...string) *executor.ExecuteResponse {
	t.Helper()

	queries := make([]executor.EngineQuery, 0, len(engines))
	for _, name := range engines {
		queries = append(queries, executor.EngineQuery{Engine: name, Query: "app=nginx"})
	}
	resp, err := exec.Execute(ctx, &executor.ExecuteRequest{Queries: queries, Mode: executor.ModePassive})
	require.NoError(t, err)
	require.NotNil(t, resp)
	return resp
}

func TestDeriveOutcomeNamesEveryWayARunCanEnd(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancel()
	expiredCtx, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expire()

	answered := map[string]*executor.EngineResultStats{
		"fofa": {Engine: "fofa", TotalAssets: 3},
	}
	oneFailed := map[string]*executor.EngineResultStats{
		"fofa":   {Engine: "fofa", TotalAssets: 3},
		"hunter": {Engine: "hunter", Error: "upstream 503"},
	}
	allFailed := map[string]*executor.EngineResultStats{
		"fofa":   {Engine: "fofa", Error: "upstream 503"},
		"hunter": {Engine: "hunter", Error: "authentication failed"},
	}

	tests := []struct {
		name  string
		ctx   context.Context
		stats map[string]*executor.EngineResultStats
		want  executor.Outcome
	}{
		{"every engine answered", context.Background(), answered, executor.OutcomeSucceeded},
		{"zero matches is still an answer", context.Background(), map[string]*executor.EngineResultStats{"fofa": {Engine: "fofa"}}, executor.OutcomeSucceeded},
		{"one engine did not answer", context.Background(), oneFailed, executor.OutcomePartial},
		{"no engine answered", context.Background(), allFailed, executor.OutcomeFailed},
		{"no engine attempted", context.Background(), map[string]*executor.EngineResultStats{}, executor.OutcomeFailed},
		{"a nil entry is not an answer", context.Background(), map[string]*executor.EngineResultStats{"fofa": nil}, executor.OutcomeFailed},
		{"cancellation wins over the tally", canceledCtx, answered, executor.OutcomeCanceled},
		{"deadline wins over the tally", expiredCtx, allFailed, executor.OutcomeTimedOut},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, executor.DeriveOutcome(tc.ctx, tc.stats))
		})
	}
}

// F6 回归：请求的引擎一个都不存在时，旧行为会让任务读出 succeeded（只有
// engine_error_count 里的数字暗示出了问题）。没有任何引擎答话就是 failed。
func TestExecuteReportsFailedWhenNoRequestedEngineAnswers(t *testing.T) {
	resp := executeOutcome(t, context.Background(), newOutcomeExecutor(), "does-not-exist")

	assert.Equal(t, executor.OutcomeFailed, resp.Outcome)
	assert.Empty(t, resp.Assets)
	require.NotEmpty(t, resp.Errors, "失败原因不能只留一个空 outcome")
	assert.Contains(t, resp.Errors[0], "does-not-exist")
}

func TestExecuteReportsPartialWhenSomeEnginesAnswer(t *testing.T) {
	working := &outcomeStubAdapter{name: "working", assets: []*model.Asset{{IP: "192.0.2.10", Port: 443}}}
	broken := &outcomeStubAdapter{name: "broken", err: errors.New("upstream 503")}

	resp := executeOutcome(t, context.Background(), newOutcomeExecutor(working, broken), "working", "broken")

	assert.Equal(t, executor.OutcomePartial, resp.Outcome)
	require.Len(t, resp.Assets, 1, "答了的那台引擎的资产必须保留")
	assert.NotEmpty(t, resp.Errors)
}

func TestExecuteReportsSucceededForAnsweredEmptyResult(t *testing.T) {
	empty := &outcomeStubAdapter{name: "empty"}

	resp := executeOutcome(t, context.Background(), newOutcomeExecutor(empty), "empty")

	assert.Equal(t, executor.OutcomeSucceeded, resp.Outcome, "查到 0 条是答案，不是失败")
	assert.Empty(t, resp.Assets)
	assert.Empty(t, resp.Errors)
}

func TestExecuteReportsCanceledWithoutClaimingFailure(t *testing.T) {
	working := &outcomeStubAdapter{name: "working", assets: []*model.Asset{{IP: "192.0.2.10", Port: 443}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	resp := executeOutcome(t, ctx, newOutcomeExecutor(working), "working")

	assert.Equal(t, executor.OutcomeCanceled, resp.Outcome)
}
