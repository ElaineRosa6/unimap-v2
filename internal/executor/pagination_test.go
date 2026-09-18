package executor_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// pagingStubAdapter 记录 Executor 实际下发的分页参数，并回报一份"上游还有
// 很多页"的结果，用来验证证据能原样穿到调用方。
type pagingStubAdapter struct {
	opts   engine.SearchOptions
	result *engine.SearchResult
}

func (a *pagingStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true}
}

func (a *pagingStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "stub"}
}

func (a *pagingStubAdapter) Authenticate(context.Context) error { return nil }

func (a *pagingStubAdapter) Search(_ context.Context, _ string, opts engine.SearchOptions) (*engine.SearchResult, error) {
	a.opts = opts
	if a.result != nil {
		return a.result, nil
	}
	return &engine.SearchResult{}, nil
}

func (a *pagingStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "stub"}, nil
}

func (a *pagingStubAdapter) IsAuthenticated() bool { return true }
func (a *pagingStubAdapter) SetProxy(string)       {}

func runPagingStub(t *testing.T, adapter *pagingStubAdapter, req *executor.ExecuteRequest) *executor.ExecuteResponse {
	t.Helper()
	registry := engine.NewEngineRegistry()
	registry.Register("stub", adapter)
	exec := executor.NewExecutor(registry, processor.NewResultProcessor())
	req.Queries = []executor.EngineQuery{{Engine: "stub", Query: "app=nginx"}}
	req.Mode = executor.ModePassive
	resp, err := exec.Execute(context.Background(), req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	return resp
}

// F5 回归：page/page_size/max_assets 必须原样到适配器，上游总数与完整度证据
// 必须原样回到调用方。过去 Executor 固定 Page=1、丢掉 MaxAssets 和上游总数。
func TestExecutorForwardsPagingRequestAndReturnsUpstreamEvidence(t *testing.T) {
	upstream := &engine.SearchResult{
		Assets: []*model.Asset{{IP: "192.0.2.1", Port: 443}, {IP: "192.0.2.2", Port: 80}},
		Pagination: engine.Pagination{
			Page: 2, PageSize: 10, UpstreamTotal: 1234, UpstreamTotalKnown: true,
		},
	}
	upstream.FinishPagination()
	adapter := &pagingStubAdapter{result: upstream}

	resp := runPagingStub(t, adapter, &executor.ExecuteRequest{PageSize: 10, MaxAssets: 25, Page: 2})

	assert.Equal(t, engine.SearchOptions{Page: 2, PageSize: 10, MaxAssets: 25}, adapter.opts,
		"page, upstream width and the asset budget must all reach the adapter")

	stats := resp.EngineStats["stub"]
	require.NotNil(t, stats)
	assert.Equal(t, 2, stats.TotalAssets)
	assert.True(t, stats.Pagination.UpstreamTotalKnown, "an upstream total of 1234 must not be dropped")
	assert.Equal(t, 1234, stats.Pagination.UpstreamTotal)
	assert.Equal(t, 2, stats.Pagination.Page)
	assert.Equal(t, 10, stats.Pagination.PageSize)
	assert.True(t, stats.Pagination.HasMore)
	assert.True(t, stats.Pagination.Truncated)
	assert.Equal(t, engine.StopReasonPageLimit, stats.Pagination.StopReason)
}

// 没有上游总数时证据必须是 unknown，而不是一个看起来确定的 0。
func TestExecutorKeepsUnknownTotalsUnknown(t *testing.T) {
	adapter := &pagingStubAdapter{result: &engine.SearchResult{
		Assets:     []*model.Asset{{IP: "192.0.2.9", Port: 22}},
		Pagination: engine.Pagination{Page: 1, PageSize: 5},
	}}
	adapter.result.FinishPagination()

	resp := runPagingStub(t, adapter, &executor.ExecuteRequest{PageSize: 5})

	stats := resp.EngineStats["stub"]
	require.NotNil(t, stats)
	assert.False(t, stats.Pagination.UpstreamTotalKnown)
	assert.False(t, stats.Pagination.HasMoreKnown)
	assert.Equal(t, engine.StopReasonUnknown, stats.Pagination.StopReason)
}

// max_assets 是最终结果预算，和上游页宽是两件事：页宽决定一次抓多少，预算
// 决定最后留下多少。
func TestMaxAssetsCapsTheFinalResultNotThePageWidth(t *testing.T) {
	adapter := &pagingStubAdapter{result: &engine.SearchResult{
		Assets: []*model.Asset{{IP: "192.0.2.1"}, {IP: "192.0.2.2"}, {IP: "192.0.2.3"}},
		Pagination: engine.Pagination{
			Page: 1, PageSize: 50, UpstreamTotal: 3, UpstreamTotalKnown: true,
		},
	}}
	adapter.result.FinishPagination()

	resp := runPagingStub(t, adapter, &executor.ExecuteRequest{PageSize: 50, MaxAssets: 2})

	assert.Len(t, resp.Assets, 2, "the result budget caps what the caller receives")
	assert.Equal(t, 50, adapter.opts.PageSize, "the budget must not silently shrink the upstream width")
	assert.Equal(t, 2, adapter.opts.MaxAssets)
}

// 消耗证据的两种形态都要原样穿到调用方：上游给了计数就带上，没给就是显式未知。
// 无论哪种，都不允许用配置单价乘条数补一个"本次扣费"出来。
func TestExecutorForwardsConsumptionEvidenceWithoutFabricatingIt(t *testing.T) {
	t.Run("upstream counters reach the caller", func(t *testing.T) {
		upstream := &engine.SearchResult{
			Assets:     []*model.Asset{{IP: "192.0.2.1", Port: 443}},
			Pagination: engine.Pagination{Page: 1, PageSize: 50, UpstreamTotal: 1, UpstreamTotalKnown: true},
			Cost: engine.SearchCost{
				Known:          true,
				Source:         "hunter search response",
				UpstreamReport: map[string]float64{"consume_quota": 3, "rest_quota": 96},
			},
		}
		upstream.FinishPagination()

		resp := runPagingStub(t, &pagingStubAdapter{result: upstream}, &executor.ExecuteRequest{PageSize: 50})

		stats := resp.EngineStats["stub"]
		require.NotNil(t, stats)
		assert.True(t, stats.Cost.Known)
		assert.Equal(t, "hunter search response", stats.Cost.Source)
		assert.Equal(t, map[string]float64{"consume_quota": 3, "rest_quota": 96}, stats.Cost.UpstreamReport)
	})

	t.Run("a silent upstream stays unknown", func(t *testing.T) {
		upstream := &engine.SearchResult{
			Assets:     []*model.Asset{{IP: "192.0.2.2", Port: 80}},
			Pagination: engine.Pagination{Page: 1, PageSize: 50, UpstreamTotal: 1, UpstreamTotalKnown: true},
		}
		upstream.FinishPagination()

		resp := runPagingStub(t, &pagingStubAdapter{result: upstream}, &executor.ExecuteRequest{PageSize: 50})

		stats := resp.EngineStats["stub"]
		require.NotNil(t, stats)
		assert.False(t, stats.Cost.Known, "no counter was sent, so consumption is unknown")
		assert.Empty(t, stats.Cost.UpstreamReport)
		assert.Empty(t, stats.Cost.Source)
	})
}
