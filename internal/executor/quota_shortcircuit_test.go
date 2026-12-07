package executor_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// quotaStubAdapter 让测试精确控制"余额已知/未知"与搜索是否真的发生。
type quotaStubAdapter struct {
	quota      *engine.QuotaStatus
	quotaErr   error
	searchHits int
}

func (a *quotaStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true}
}

func (a *quotaStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "stub"}
}

func (a *quotaStubAdapter) Authenticate(context.Context) error { return nil }

func (a *quotaStubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	a.searchHits++
	return &engine.SearchResult{Assets: []*model.Asset{{IP: "192.0.2.10", Port: 443}}}, nil
}

func (a *quotaStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return a.quota, a.quotaErr
}

func (a *quotaStubAdapter) IsAuthenticated() bool { return true }
func (a *quotaStubAdapter) SetProxy(string)       {}

func runQuotaStub(t *testing.T, adapter *quotaStubAdapter) *executor.ExecuteResponse {
	t.Helper()

	registry := engine.NewEngineRegistry()
	registry.Register("stub", adapter)
	exec := executor.NewExecutor(registry, processor.NewResultProcessor())

	resp, err := exec.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: []executor.EngineQuery{{Engine: "stub", Query: "app=nginx"}},
		Mode:    executor.ModePassive,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	return resp
}

// F4 回归：余额未知（余额为 0 但没被确认为 0）不能被当成额度耗尽短路掉整个
// 查询，否则上游故障会被放大成错误的"额度耗尽"。
func TestUnknownBalanceDoesNotShortCircuitTheQuery(t *testing.T) {
	adapter := &quotaStubAdapter{quota: &engine.QuotaStatus{
		Engine: "stub", HasAPIKey: true, BalanceKnown: false, APIKeyBalance: 0,
	}}

	resp := runQuotaStub(t, adapter)

	assert.Equal(t, 1, adapter.searchHits, "余额未知时必须照常发起查询")
	assert.Empty(t, resp.Errors, "未知余额不能产生 quota exhausted")
	assert.Len(t, resp.Assets, 1)
}

// 配额查询本身失败同样只是"未知"，不是耗尽。
func TestFailedQuotaLookupDoesNotShortCircuitTheQuery(t *testing.T) {
	adapter := &quotaStubAdapter{quotaErr: errors.New("quota backend unavailable")}

	resp := runQuotaStub(t, adapter)

	assert.Equal(t, 1, adapter.searchHits)
	assert.Empty(t, resp.Errors)
	assert.Len(t, resp.Assets, 1)
}

// 只有"已确认余额为零"才允许短路。
func TestConfirmedZeroBalanceShortCircuitsTheQuery(t *testing.T) {
	adapter := &quotaStubAdapter{quota: &engine.QuotaStatus{
		Engine: "stub", HasAPIKey: true, BalanceKnown: true, APIKeyBalance: 0,
	}}

	resp := runQuotaStub(t, adapter)

	assert.Zero(t, adapter.searchHits, "确认耗尽时不应再发查询")
	require.NotEmpty(t, resp.Errors)
	assert.Contains(t, resp.Errors[0], "quota exhausted")
	assert.Empty(t, resp.Assets)
}

// 余额已知且为正时照常查询。
func TestPositiveBalanceQueriesNormally(t *testing.T) {
	adapter := &quotaStubAdapter{quota: &engine.QuotaStatus{
		Engine: "stub", HasAPIKey: true, BalanceKnown: true, APIKeyBalance: 12,
	}}

	resp := runQuotaStub(t, adapter)

	assert.Equal(t, 1, adapter.searchHits)
	assert.Len(t, resp.Assets, 1)
	assert.Empty(t, resp.Errors)
}
