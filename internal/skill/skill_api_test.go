package skill_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// newTestServer builds a SkillAPIServer with an empty registry and its routes
// registered, returning the HTTP handler ready for use with httptest.
func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	registry := skill.NewSkillRegistry()
	server := skill.NewSkillAPIServer(registry)
	server.RegisterRoutes()
	return server.Handler()
}

// decodeResponse decodes a recorded body into a SkillAPIResponse.
func decodeResponse(t *testing.T, rec *httptest.ResponseRecorder) skill.SkillAPIResponse {
	t.Helper()
	var resp skill.SkillAPIResponse
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&resp))
	return resp
}

func TestSkillAPI_ListTools_Empty(t *testing.T) {
	handler := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/skill/v1/tools", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	resp := decodeResponse(t, rec)
	assert.True(t, resp.Success)
	assert.Nil(t, resp.Error, "error should be nil")

	data, ok := resp.Data.(map[string]interface{})
	require.True(t, ok, "data should be an object")

	tools, ok := data["tools"].([]interface{})
	require.True(t, ok, "tools should be an array")
	assert.Empty(t, tools, "empty registry should yield an empty tools array")

	// Meta count should reflect the empty tool list.
	if meta, ok := resp.Meta["count"].(float64); ok {
		assert.Equal(t, float64(0), meta)
	}
}

func TestSkillAPI_LegacyRoute(t *testing.T) {
	handler := newTestServer(t)

	// The legacy /mcp/v1/ prefix must remain backward compatible.
	req := httptest.NewRequest(http.MethodGet, "/mcp/v1/tools", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	resp := decodeResponse(t, rec)
	assert.True(t, resp.Success)

	data, ok := resp.Data.(map[string]interface{})
	require.True(t, ok, "data should be an object")
	tools, ok := data["tools"].([]interface{})
	require.True(t, ok, "tools should be an array")
	assert.Empty(t, tools)
}

func TestSkillAPI_ExecuteMissingName(t *testing.T) {
	handler := newTestServer(t)

	body := strings.NewReader(`{"name":"","arguments":{}}`)
	req := httptest.NewRequest(http.MethodPost, "/skill/v1/execute", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)

	resp := decodeResponse(t, rec)
	assert.False(t, resp.Success)
	require.NotNil(t, resp.Error)
	assert.Equal(t, "MISSING_NAME", resp.Error.Code)
	assert.Contains(t, resp.Error.Message, "name")
}

func TestSkillAPI_ListToolsUsesDeterministicSharedDescriptors(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewEngineSkill(engine.NewEngineRegistry()))
	registry.Register(skill.NewQuerySkill(nil, nil))
	registry.Register(skill.NewQuotaSkill(nil, engine.NewEngineRegistry()))
	server := skill.NewSkillAPIServer(registry)
	server.RegisterRoutes()

	req := httptest.NewRequest(http.MethodGet, "/skill/v1/tools", nil)
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	resp := decodeResponse(t, rec)
	data := resp.Data.(map[string]interface{})
	tools := data["tools"].([]interface{})
	require.Len(t, tools, 3)
	assert.Equal(t, "check_quota", tools[0].(map[string]interface{})["name"])
	assert.Equal(t, "get_engine_info", tools[1].(map[string]interface{})["name"])
	assert.Equal(t, "query_assets", tools[2].(map[string]interface{})["name"])

	queryTool := tools[2].(map[string]interface{})
	assert.Equal(t, "2.0.0", queryTool["annotations"].(map[string]interface{})["version"])
	inputSchema := queryTool["inputSchema"].(map[string]interface{})
	properties := inputSchema["properties"].(map[string]interface{})
	queries := properties["queries"].(map[string]interface{})
	assert.Equal(t, "object", queries["type"])
	_, hasGlobalMinProperties := queries["minProperties"]
	assert.False(t, hasGlobalMinProperties)
	assert.Equal(t, "string", queries["additionalProperties"].(map[string]interface{})["type"])
	assert.Equal(t, float64(1000), properties["max_assets"].(map[string]interface{})["default"])
	assert.Equal(t, "string", properties["engines"].(map[string]interface{})["items"].(map[string]interface{})["type"])
	anyOf := inputSchema["anyOf"].([]interface{})
	assert.Len(t, anyOf, 2)
	assert.Equal(t, float64(1), anyOf[1].(map[string]interface{})["properties"].(map[string]interface{})["queries"].(map[string]interface{})["minProperties"])

	// Skill REST 与 MCP 共用同一份描述符：返回契约也必须在这里可见。
	outputSchema := queryTool["outputSchema"].(map[string]interface{})
	assert.Equal(t, "object", outputSchema["type"])
	outputProperties := outputSchema["properties"].(map[string]interface{})
	for _, name := range []string{"assets", "total", "engine_stats", "errors"} {
		_, exposed := outputProperties[name]
		assert.True(t, exposed, "Skill REST tool list must document %s", name)
	}
}

type stubReachProber struct{}

func (stubReachProber) CheckAll(_ context.Context, _ []string) []reachability.Result {
	return nil
}

func (stubReachProber) Limits() reachability.Limits {
	return reachability.Limits{Timeout: time.Second, Concurrency: 1, MaxDomains: 5}
}

func TestSkillAPI_CheckReachabilityRequiresScanPermission(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewReachabilitySkill(stubReachProber{}))
	server := skill.NewSkillAPIServer(registry)
	server.RegisterRoutes()

	km := auth.NewAPIKeyManager("")
	t.Cleanup(km.Stop)
	execKey, err := km.GenerateAPIKey("exec-only", []string{string(auth.PermissionAPIExecute)}, time.Hour)
	require.NoError(t, err)
	scanKey, err := km.GenerateAPIKey("scan", []string{string(auth.PermissionAPIExecute), string(auth.PermissionAPIScan)}, time.Hour)
	require.NoError(t, err)

	protected := auth.NewAuthMiddleware(km).RequireAPIKey(string(auth.PermissionAPIExecute))(server.Handler())

	makeReq := func(key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/skill/v1/execute", strings.NewReader(`{"name":"check_reachability","arguments":{"domains":["example.com"]}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", key)
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		return rec
	}

	denied := makeReq(execKey.Key)
	assert.Equal(t, http.StatusForbidden, denied.Code)

	allowed := makeReq(scanKey.Key)
	assert.Equal(t, http.StatusOK, allowed.Code)
}

func TestSkillAPI_QueryAssetsActiveRequiresScanPermission(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewQuerySkill(nil, nil))
	server := skill.NewSkillAPIServer(registry)
	server.RegisterRoutes()

	km := auth.NewAPIKeyManager("")
	t.Cleanup(km.Stop)
	execKey, err := km.GenerateAPIKey("exec-only", []string{string(auth.PermissionAPIExecute)}, time.Hour)
	require.NoError(t, err)
	protected := auth.NewAuthMiddleware(km).RequireAPIKey(string(auth.PermissionAPIExecute))(server.Handler())

	for _, payload := range []string{
		`{"name":"query_assets","arguments":{"query":"port=80","engines":["fofa"],"mode":"active"}}`,
		`{"name":"query_assets","arguments":{"query":"port=80","engines":["fofa"],"verify_alive":true}}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/skill/v1/execute", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", execKey.Key)
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, "payload: %s", payload)
	}
}

type disabledTestSkill struct{ skillName string }

func (d disabledTestSkill) Name() string        { return d.skillName }
func (d disabledTestSkill) Description() string { return "disabled" }
func (d disabledTestSkill) Version() string     { return "1.0" }
func (d disabledTestSkill) IsEnabled() bool     { return false }
func (d disabledTestSkill) GetSchema() skill.SkillSchema {
	return skill.SkillSchema{Name: d.skillName}
}
func (d disabledTestSkill) Execute(context.Context, map[string]interface{}) (interface{}, error) {
	return "should-not-run", nil
}

func TestSkillAPI_RejectsDisabledSkillsOnGetSchemaAndExecute(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(disabledTestSkill{skillName: "disabled_tool"})
	server := skill.NewSkillAPIServer(registry)
	server.RegisterRoutes()
	h := server.Handler()

	for _, path := range []string{"/skill/v1/tools/disabled_tool", "/skill/v1/schema/disabled_tool"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusNotFound, rec.Code, "path: %s", path)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/skill/v1/call", strings.NewReader(`{"name":"disabled_tool","arguments":{}}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}
