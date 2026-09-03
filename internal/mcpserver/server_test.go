package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type queryServiceSpy struct {
	nativeQueries map[string]string
	gotContext    bool
}

func (s *queryServiceSpy) ExecuteQuery(_ context.Context, _ string, _ []string, _ int) (interface{}, []string, map[string]int, error) {
	return []interface{}{"legacy"}, nil, map[string]int{"legacy": 1}, nil
}

func (s *queryServiceSpy) ExecuteNativeQuery(ctx context.Context, queries map[string]string, _ int) (interface{}, []string, map[string]int, error) {
	s.gotContext = ctx != nil
	s.nativeQueries = make(map[string]string, len(queries))
	for name, query := range queries {
		s.nativeQueries[name] = query
	}
	return []interface{}{"native"}, nil, map[string]int{"fofa": 1, "hunter": 1}, nil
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
	anyOf := inputSchema["anyOf"].([]interface{})
	assert.Len(t, anyOf, 2)
	assert.Equal(t, float64(1), anyOf[1].(map[string]interface{})["properties"].(map[string]interface{})["queries"].(map[string]interface{})["minProperties"])

	call, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "query_assets",
		Arguments: map[string]interface{}{
			"queries": map[string]string{
				"hunter": "web.title=TARGET",
				"fofa":   "title=TARGET && port=443",
			},
		},
	})
	require.NoError(t, err)
	assert.False(t, call.IsError)
	assert.True(t, queryService.gotContext)
	assert.Equal(t, map[string]string{
		"fofa":   "title=TARGET && port=443",
		"hunter": "web.title=TARGET",
	}, queryService.nativeQueries)
	assert.NotNil(t, call.StructuredContent)

	legacyCall, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "query_assets",
		Arguments: map[string]interface{}{
			"query":   "title=login",
			"queries": map[string]string{},
		},
	})
	require.NoError(t, err)
	assert.False(t, legacyCall.IsError, "a valid query with an empty native map stays compatible")

	errorCall, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "query_assets", Arguments: map[string]interface{}{}})
	require.NoError(t, err)
	assert.True(t, errorCall.IsError, "Skill validation failures must stay tool errors")
}
