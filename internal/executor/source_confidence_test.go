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

// sourceStubAdapter 照原样回报一份结果，用来验证"通道来源"和"关键词置信度"
// 这两条证据能穿到调用方。
type sourceStubAdapter struct {
	result *engine.SearchResult
}

func (a *sourceStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true}
}

func (a *sourceStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "stub"}
}

func (a *sourceStubAdapter) Authenticate(context.Context) error { return nil }

func (a *sourceStubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	return a.result, nil
}

func (a *sourceStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "stub"}, nil
}

func (a *sourceStubAdapter) IsAuthenticated() bool { return true }
func (a *sourceStubAdapter) SetProxy(string)       {}

func runSourceStub(t *testing.T, adapter *sourceStubAdapter, query string) *executor.ExecuteResponse {
	t.Helper()
	registry := engine.NewEngineRegistry()
	registry.Register("stub", adapter)
	exec := executor.NewExecutor(registry, processor.NewResultProcessor())
	resp, err := exec.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: []executor.EngineQuery{{Engine: "stub", Query: query}},
		Mode:    executor.ModePassive,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	return resp
}

func fuzzySearchResult() *engine.SearchResult {
	return &engine.SearchResult{
		Assets: []*model.Asset{
			{IP: "192.0.2.1", Port: 443, Title: "正元智慧一卡通"},
			{IP: "192.0.2.2", Port: 443, Title: "正元智慧一卡通登录"},
			{IP: "192.0.2.3", Port: 443, Title: "正元智慧"},
		},
		Stats: &engine.SearchStats{Channel: "api"},
	}
}

// 模糊关键词查询要带上置信度判定：这类查询实测误报率 70%–99%，直接当资产用是错的。
func TestExecuteAssessesKeywordConfidenceOnlyForFuzzyQueries(t *testing.T) {
	fuzzy := runSourceStub(t, &sourceStubAdapter{result: fuzzySearchResult()}, "正元智慧")
	require.Contains(t, fuzzy.KeywordConfidence, "stub")
	assert.Equal(t, processor.KeywordConfidenceHigh, fuzzy.KeywordConfidence["stub"].Level)
	assert.NotEmpty(t, fuzzy.KeywordConfidence["stub"].Reason)

	field := runSourceStub(t, &sourceStubAdapter{result: fuzzySearchResult()}, `title="正元智慧"`)
	assert.Empty(t, field.KeywordConfidence, "带字段的查询精度由能力表描述，不该再报关键词置信度")
}

// 结果走的是哪条通道要能透到调用方：回退到浏览器会话时，调用方必须看得出这次
// 是会话答的，而不是 API。
func TestExecuteReportsChannelSource(t *testing.T) {
	browser := &engine.SearchResult{
		Assets: []*model.Asset{{IP: "192.0.2.1", Port: 443}},
		Stats:  &engine.SearchStats{Channel: "cookie"},
		Source: engine.SourceBrowser,
	}
	resp := runSourceStub(t, &sourceStubAdapter{result: browser}, `ip="192.0.2.1"`)

	require.Contains(t, resp.EngineStats, "stub")
	assert.Equal(t, engine.SourceBrowser, resp.EngineStats["stub"].Source)
}
