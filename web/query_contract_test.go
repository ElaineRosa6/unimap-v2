package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	v2 "github.com/ElaineRosa6/unimap-v2/web/api/v2"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type contractAdapter struct{ calls int32 }

func (a *contractAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "mock", Enabled: true, AuthMethod: engine.AuthMethodNone}
}
func (a *contractAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "mock"}
}
func (a *contractAdapter) Authenticate(context.Context) error { return nil }
func (a *contractAdapter) Search(_ context.Context, _ string, opts engine.SearchOptions) (*engine.SearchResult, error) {
	atomic.AddInt32(&a.calls, 1)
	result := &engine.SearchResult{
		Assets: []*model.Asset{{IP: "192.0.2.10", Port: 443, Protocol: "https", Source: "mock"}},
		Pagination: engine.Pagination{
			Page:               opts.EffectivePage(),
			PageSize:           opts.EffectivePageSize(50, 10000),
			UpstreamTotal:      1,
			UpstreamTotalKnown: true,
		},
	}
	result.FinishPagination()
	return result, nil
}
func (a *contractAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "mock"}, nil
}
func (a *contractAdapter) IsAuthenticated() bool { return true }
func (a *contractAdapter) SetProxy(string)       {}

type contractServerInfo struct{}

func (contractServerInfo) GetVersion() string       { return "test" }
func (contractServerInfo) GetUptime() time.Duration { return time.Second }

func TestAPIAndSkillShareQueryContractAndCache(t *testing.T) {
	registry := engine.NewEngineRegistry()
	adapter := &contractAdapter{}
	registry.Register("mock", adapter)
	facade := service.NewV2QueryService(registry)

	handler := v2.NewHandler(facade, contractServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	// page_size 与 max_assets 都进 facade 缓存键：这里两侧给同一组值，验证
	// 的是"等价请求共享缓存"，不是"默认值恰好相同"。
	req := httptest.NewRequest(http.MethodPost, "/api/v2/query", bytes.NewBufferString(`{"query":"port=443","engines":["mock"],"page_size":10,"max_assets":10}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var apiBody struct {
		Data struct {
			TotalCount  int            `json:"total_count"`
			EngineStats map[string]int `json:"engine_stats"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &apiBody))

	querySkill := skill.NewQuerySkill(skillruntime.NewQueryServiceAdapter(facade), nil)
	result, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"query": "port=443", "engines": []string{"mock"}, "page_size": 10, "max_assets": 10,
	})
	require.NoError(t, err)
	skillBody := result.(map[string]interface{})

	assert.Equal(t, 1, apiBody.Data.TotalCount)
	assert.Equal(t, 1, apiBody.Data.EngineStats["mock"])
	assert.Equal(t, 1, skillBody["total"])
	assert.Equal(t, map[string]int{"mock": 1}, skillBody["engine_stats"])
	// 逐引擎完整度证据必须随 Skill 结果一起出来，否则调用方没法判断结果
	// 是不是只取了第一页。
	sources, ok := skillBody["sources"].(map[string]executor.EngineResultStats)
	require.True(t, ok, "skill result must carry per-engine sources")
	assert.Equal(t, 10, sources["mock"].Pagination.PageSize)
	assert.Equal(t, int32(1), atomic.LoadInt32(&adapter.calls), "Skill must reuse the facade cache instead of issuing a second remote query")

	nativeResult, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"queries":    map[string]interface{}{"mock": "port=443"},
		"page_size":  10,
		"max_assets": 10,
	})
	require.NoError(t, err)
	nativeBody := nativeResult.(map[string]interface{})
	assert.Equal(t, 1, nativeBody["total"])
	assert.Equal(t, int32(1), atomic.LoadInt32(&adapter.calls), "native Skill queries must converge on the same facade cache")

	// The Skill result is what an LLM reads, so the server-computed reliability
	// must survive serialization instead of being dropped on the way out.
	assetsJSON, err := json.Marshal(nativeBody["assets"])
	require.NoError(t, err)
	var assets []map[string]interface{}
	require.NoError(t, json.Unmarshal(assetsJSON, &assets))
	require.Len(t, assets, 1)
	assert.Equal(t, "192.0.2.10", assets[0]["ip"])
	assert.Equal(t, "L0", assets[0]["reliability"])
	assert.Equal(t, float64(1), assets[0]["source_count"])
	assert.Equal(t, []interface{}{"mock"}, assets[0]["sources"])
	assert.Equal(t, false, assets[0]["verified"])
}
