package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	v2 "github.com/ElaineRosa6/unimap-v2/web/api/v2"
)

// outcomeAdapter 控制单台引擎答不答，让三条传输面对同一组引擎状态。
type outcomeAdapter struct {
	name   string
	assets []*model.Asset
	err    error
	quota  *engine.QuotaStatus
}

func (a *outcomeAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: a.name, Enabled: true, AuthMethod: engine.AuthMethodNone}
}

func (a *outcomeAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: a.name}
}

func (a *outcomeAdapter) Authenticate(context.Context) error { return nil }

func (a *outcomeAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	if a.err != nil {
		return nil, a.err
	}
	result := &engine.SearchResult{Assets: a.assets}
	result.FinishPagination()
	return result, nil
}

func (a *outcomeAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	if a.quota != nil {
		return a.quota, nil
	}
	return &engine.QuotaStatus{Engine: a.name}, nil
}

func (a *outcomeAdapter) IsAuthenticated() bool { return true }

func (a *outcomeAdapter) SetProxy(string) {}

// 一次运行在两套传输上分别结束时，REST、Skill 与 MCP 必须报同一个 outcome：
// 成功空结果、全部失败、部分失败和引擎不存在都不能各说各话。
func TestOutcomeVocabularyIsIdenticalOnRESTAndSkillAndMCP(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("answers", &outcomeAdapter{name: "answers", assets: []*model.Asset{{IP: "192.0.2.10", Port: 443, Protocol: "https", Source: "answers"}}})
	registry.Register("empty", &outcomeAdapter{name: "empty"})
	registry.Register("broken", &outcomeAdapter{name: "broken", err: errors.New("upstream 503")})
	// 余额未知（余额为 0 但没被确认为 0）不是"额度耗尽"：这台引擎必须照常查询，
	// 结果与成功运行一致，而不是把上游故障放大成额度错误。
	registry.Register("unknown-balance", &outcomeAdapter{
		name:   "unknown-balance",
		assets: []*model.Asset{{IP: "192.0.2.11", Port: 443, Protocol: "https", Source: "unknown-balance"}},
		quota:  &engine.QuotaStatus{Engine: "unknown-balance", HasAPIKey: true, BalanceKnown: false, APIKeyBalance: 0},
	})

	facade := service.NewV2QueryService(registry)
	handler := v2.NewHandler(facade, contractServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	querySkill := skill.NewQuerySkill(skillruntime.NewQueryServiceAdapter(facade), nil)
	skillRegistry := skill.NewSkillRegistry()
	skillRegistry.Register(querySkill)
	callMCP := newMCPQueryOutcomeCaller(t, skillRegistry)

	tests := []struct {
		name    string
		queries map[string]interface{}
		want    string
		// assets 是这次运行应该返回的资产条数：outcome 一致但资产被吞掉同样是
		// 语义不一致（例如未知额度被当成额度耗尽短路）。
		assets int
	}{
		{"every engine answered", map[string]interface{}{"answers": "port=443"}, "succeeded", 1},
		{"answered with zero matches", map[string]interface{}{"empty": "port=443"}, "succeeded", 0},
		{"some engines answered", map[string]interface{}{"answers": "port=443", "broken": "port=443"}, "partial", 1},
		{"no engine answered", map[string]interface{}{"broken": "port=443"}, "failed", 0},
		{"engine is not registered", map[string]interface{}{"does-not-exist": "port=443"}, "failed", 0},
		{"quota unknown is not quota exhausted", map[string]interface{}{"unknown-balance": "port=443"}, "succeeded", 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rest := restQueryResult(t, router, tc.queries)
			fromSkill := skillQueryResult(t, querySkill, tc.queries)
			fromMCP := callMCP(tc.queries)

			assert.Equal(t, tc.want, rest.outcome, "REST outcome")
			assert.Equal(t, tc.want, fromSkill.outcome, "Skill outcome")
			assert.Equal(t, tc.want, fromMCP.outcome, "MCP outcome")
			assert.Equal(t, tc.assets, rest.total, "REST asset count")
			assert.Equal(t, tc.assets, fromSkill.total, "Skill asset count")
			assert.Equal(t, tc.assets, fromMCP.total, "MCP asset count")
		})
	}
}

// queryOutcome 是一次运行的判定与规模，用来同时校验"结论"和"证据还在"。
type queryOutcome struct {
	outcome string
	total   int
}

func restQueryResult(t *testing.T, router *mux.Router, queries map[string]interface{}) queryOutcome {
	t.Helper()

	body, err := json.Marshal(map[string]interface{}{"queries": queries, "max_assets": 10})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/query", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	var envelope struct {
		Data struct {
			Outcome    string `json:"outcome"`
			TotalCount int    `json:"total_count"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	return queryOutcome{outcome: envelope.Data.Outcome, total: envelope.Data.TotalCount}
}

func skillQueryResult(t *testing.T, target skill.Skill, queries map[string]interface{}) queryOutcome {
	t.Helper()

	result, err := target.Execute(context.Background(), map[string]interface{}{"queries": queries})
	require.NoError(t, err)

	body, ok := result.(map[string]interface{})
	require.True(t, ok)
	outcome, ok := body["outcome"].(string)
	require.True(t, ok, "Skill result must carry outcome")
	total, ok := body["total"].(int)
	require.True(t, ok, "Skill result must carry total")
	return queryOutcome{outcome: outcome, total: total}
}

// newMCPQueryOutcomeCaller 起一个真实的 Streamable HTTP MCP 会话，按 query_assets
// 的结构化返回读 outcome。
func newMCPQueryOutcomeCaller(t *testing.T, registry *skill.SkillRegistry) func(map[string]interface{}) queryOutcome {
	t.Helper()

	httpServer := httptest.NewServer(mcpserver.NewHandler(registry))
	t.Cleanup(httpServer.Close)

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "outcome-contract", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	return func(queries map[string]interface{}) queryOutcome {
		call, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "query_assets",
			Arguments: map[string]interface{}{"queries": queries},
		})
		require.NoError(t, err)
		require.False(t, call.IsError, "MCP tool call must not fail: %v", call.Content)

		encoded, err := json.Marshal(call.StructuredContent)
		require.NoError(t, err)
		var body map[string]interface{}
		require.NoError(t, json.Unmarshal(encoded, &body))

		outcome, ok := body["outcome"].(string)
		require.True(t, ok, "MCP structured result must carry outcome")
		total, ok := body["total"].(float64)
		require.True(t, ok, "MCP structured result must carry total")
		return queryOutcome{outcome: outcome, total: int(total)}
	}
}

// F7 回归（传输层）：同一 IP:port 上的多个 hostname 必须能从各条传输的返回里读到，
// 否则"端点合并成一条"就等于把域名证据丢掉。
func TestSharedEndpointHostEvidenceReachesEverySurface(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", &outcomeAdapter{name: "fofa", assets: []*model.Asset{
		{IP: "192.0.2.20", Port: 443, Protocol: "https", Host: "a.example.test"},
	}})
	registry.Register("hunter", &outcomeAdapter{name: "hunter", assets: []*model.Asset{
		{IP: "192.0.2.20", Port: 443, Protocol: "https", Host: "b.example.test"},
	}})

	facade := service.NewV2QueryService(registry)
	handler := v2.NewHandler(facade, contractServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	want := `[{"host":"a.example.test","sources":["fofa"]},{"host":"b.example.test","sources":["hunter"]}]`

	post := func(path string, payload interface{}) []json.RawMessage {
		t.Helper()

		body, err := json.Marshal(payload)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body)))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var envelope struct {
			Data struct {
				Assets []struct {
					Hosts json.RawMessage `json:"hosts"`
				} `json:"assets"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))

		hosts := make([]json.RawMessage, 0, len(envelope.Data.Assets))
		for _, asset := range envelope.Data.Assets {
			hosts = append(hosts, asset.Hosts)
		}
		return hosts
	}

	queries := map[string]string{"fofa": "port=443", "hunter": "port=443"}

	queryAssets := post("/api/v2/query", map[string]interface{}{"queries": queries, "max_assets": 10})
	require.Len(t, queryAssets, 1)
	assert.JSONEq(t, want, string(queryAssets[0]), "/api/v2/query 必须带上共享端点的 hosts")

	searchAssets := post("/api/v2/search", map[string]interface{}{
		"queries":    []map[string]string{{"engine": "fofa", "query": "port=443"}, {"engine": "hunter", "query": "port=443"}},
		"max_assets": 10,
	})
	require.Len(t, searchAssets, 1)
	assert.JSONEq(t, want, string(searchAssets[0]), "/api/v2/search 必须带上共享端点的 hosts")

	result, err := skill.NewQuerySkill(skillruntime.NewQueryServiceAdapter(facade), nil).Execute(
		context.Background(),
		map[string]interface{}{"queries": map[string]interface{}{"fofa": "port=443", "hunter": "port=443"}},
	)
	require.NoError(t, err)
	body, ok := result.(map[string]interface{})
	require.True(t, ok)

	encoded, err := json.Marshal(body["assets"])
	require.NoError(t, err)
	var skillAssets []struct {
		Hosts json.RawMessage `json:"hosts"`
	}
	require.NoError(t, json.Unmarshal(encoded, &skillAssets))
	require.Len(t, skillAssets, 1)
	assert.JSONEq(t, want, string(skillAssets[0].Hosts), "Skill 必须带上共享端点的 hosts")
}
