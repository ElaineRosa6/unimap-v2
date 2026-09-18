package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type queryServiceSpy struct {
	nativeQueries map[string]string
	nativeOpts    skill.QueryOptions
	gotContext    bool
}

func (s *queryServiceSpy) ExecuteNativeQuery(ctx context.Context, opts skill.QueryOptions) (skill.NativeQueryResult, error) {
	s.gotContext = ctx != nil
	s.nativeOpts = opts
	s.nativeQueries = make(map[string]string, len(opts.Queries))
	for name, query := range opts.Queries {
		s.nativeQueries[name] = query
	}
	return skill.NativeQueryResult{
		Assets: []interface{}{"native"},
		Sources: map[string]executor.EngineResultStats{
			"fofa":   {Engine: "fofa", TotalAssets: 1},
			"hunter": {Engine: "hunter", TotalAssets: 1},
		},
		Outcome: executor.OutcomeSucceeded,
	}, nil
}

func (s *queryServiceSpy) ResolveEngines(engines []string) []string { return engines }

func TestStreamableHTTPInitializesListsAndCallsSkills(t *testing.T) {
	queryService := &queryServiceSpy{}
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewQuerySkill(queryService, nil))
	registry.Register(skill.NewQuotaSkill(nil, nil))
	registry.Register(skill.NewEngineSkill(nil))

	httpServer := httptest.NewServer(mcpserver.NewHandler(registry))
	defer httpServer.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-test-client", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 3)
	assert.Equal(t, "check_quota", tools.Tools[0].Name)
	assert.Equal(t, "get_engine_info", tools.Tools[1].Name)
	assert.Equal(t, "query_assets", tools.Tools[2].Name)

	var inputSchema map[string]interface{}
	schemaBytes, err := json.Marshal(tools.Tools[2].InputSchema)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(schemaBytes, &inputSchema))
	properties := inputSchema["properties"].(map[string]interface{})
	queries := properties["queries"].(map[string]interface{})
	assert.Equal(t, "string", queries["additionalProperties"].(map[string]interface{})["type"])
	_, hasGlobalMinProperties := queries["minProperties"]
	assert.False(t, hasGlobalMinProperties)
	assert.Equal(t, "string", properties["engines"].(map[string]interface{})["items"].(map[string]interface{})["type"])
	for _, name := range []string{"max_assets", "mode", "verify_alive", "min_reliability"} {
		_, exposed := properties[name]
		assert.True(t, exposed, "the schema published to MCP clients must expose %s", name)
	}
	anyOf := inputSchema["anyOf"].([]interface{})
	assert.Len(t, anyOf, 2)
	assert.Equal(t, float64(1), anyOf[1].(map[string]interface{})["properties"].(map[string]interface{})["queries"].(map[string]interface{})["minProperties"])

	// 工具列表必须把返回契约一起发出去，否则 MCP 客户端只能从描述里猜结果结构。
	outputBytes, err := json.Marshal(tools.Tools[2].OutputSchema)
	require.NoError(t, err)
	var outputSchema map[string]interface{}
	require.NoError(t, json.Unmarshal(outputBytes, &outputSchema))
	assert.Equal(t, "object", outputSchema["type"])
	assert.NotEmpty(t, outputSchema["description"])
	outputProperties := outputSchema["properties"].(map[string]interface{})
	for _, name := range []string{"assets", "total", "engine_stats", "errors"} {
		_, exposed := outputProperties[name]
		assert.True(t, exposed, "the output schema must document %s", name)
	}

	call, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "query_assets",
		Arguments: map[string]interface{}{
			"queries": map[string]string{
				"hunter": "web.title=TARGET",
				"fofa":   "title=TARGET && port=443",
			},
			"mode":            "aggressive",
			"verify_alive":    true,
			"min_reliability": 2,
			"max_assets":      25,
		},
	})
	require.NoError(t, err)
	assert.False(t, call.IsError)
	assert.True(t, queryService.gotContext)
	assert.Equal(t, map[string]string{
		"fofa":   "title=TARGET && port=443",
		"hunter": "web.title=TARGET",
	}, queryService.nativeQueries)
	assert.Equal(t, skill.QueryOptions{
		Queries: map[string]string{
			"fofa":   "title=TARGET && port=443",
			"hunter": "web.title=TARGET",
		},
		Mode:           "aggressive",
		PageSize:       50,
		MaxAssets:      25,
		Page:           1,
		VerifyAlive:    true,
		MinReliability: 2,
	}, queryService.nativeOpts, "execution options must survive the MCP transport")
	assert.NotNil(t, call.StructuredContent)

	legacyCall, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "query_assets",
		Arguments: map[string]interface{}{
			"query":   "title=login",
			"queries": map[string]string{},
			"engines": []string{"fofa"},
		},
	})
	require.NoError(t, err)
	assert.False(t, legacyCall.IsError, "a valid query with an empty native map stays compatible")
	assert.Equal(t, map[string]string{"fofa": "title=login"}, queryService.nativeQueries,
		"the legacy query must be broadcast to the resolved engines")
	assert.Equal(t, "passive", queryService.nativeOpts.Mode, "an omitted mode must fall back to the default")

	unavailableCall, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "query_assets",
		Arguments: map[string]interface{}{
			"query":   "title=login",
			"queries": map[string]string{},
		},
	})
	require.NoError(t, err)
	assert.True(t, unavailableCall.IsError, "with no engine available the skill must fail loudly instead of sending an empty query map")

	errorCall, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "query_assets", Arguments: map[string]interface{}{}})
	require.NoError(t, err)
	assert.True(t, errorCall.IsError, "Skill validation failures must stay tool errors")
}
