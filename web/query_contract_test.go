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
func (a *contractAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	atomic.AddInt32(&a.calls, 1)
	return &engine.SearchResult{Assets: []*model.Asset{{IP: "192.0.2.10", Port: 443, Protocol: "https", Source: "mock"}}, Total: 1}, nil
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
	req := httptest.NewRequest(http.MethodPost, "/api/v2/query", bytes.NewBufferString(`{"query":"port=443","engines":["mock"],"page_size":10}`))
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
		"query": "port=443", "engines": []string{"mock"}, "max_assets": 10,
	})
	require.NoError(t, err)
	skillBody := result.(map[string]interface{})

	assert.Equal(t, 1, apiBody.Data.TotalCount)
	assert.Equal(t, 1, apiBody.Data.EngineStats["mock"])
	assert.Equal(t, 1, skillBody["total"])
	assert.Equal(t, map[string]int{"mock": 1}, skillBody["engine_stats"])
	assert.Equal(t, int32(1), atomic.LoadInt32(&adapter.calls), "Skill must reuse the facade cache instead of issuing a second remote query")

	nativeResult, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"queries":    map[string]interface{}{"mock": "port=443"},
		"max_assets": 10,
	})
	require.NoError(t, err)
	nativeBody := nativeResult.(map[string]interface{})
	assert.Equal(t, 1, nativeBody["total"])
	assert.Equal(t, int32(1), atomic.LoadInt32(&adapter.calls), "native Skill queries must converge on the same facade cache")
}
