package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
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
	// 三个技能 + get_task（异步读结果的入口）。按名字取，不按角标取：
	// 再加一个传输层工具时这里不该再改一遍。
	require.Len(t, tools.Tools, 4)
	for _, name := range []string{"check_quota", "get_engine_info", "query_assets", "get_task"} {
		assert.NotNil(t, toolByName(t, tools, name), "%s must be published", name)
	}
	queryTool := toolByName(t, tools, "query_assets")

	var inputSchema map[string]interface{}
	schemaBytes, err := json.Marshal(queryTool.InputSchema)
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
	outputBytes, err := json.Marshal(queryTool.OutputSchema)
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

// 宿主信息只能从 MCP 会话里读到：这个用例走完整的客户端/服务端链路，证明
// initialize 带下来的 clientInfo 真的到了技能手里。做不到这一点，宿主层自检就
// 只能永远标 unverified，而使用者会以为工具坏了。
func TestToolHandlersSeeTheMCPClientInfo(t *testing.T) {
	inputs := skillruntime.SelfCheckInputs{ConfigPath: "configs/config.yaml", Config: &config.Config{}}
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewSelfCheckSkill(func(ctx context.Context) selfcheck.Snapshot {
		return skillruntime.BuildSelfCheckSnapshot(ctx, inputs)
	}))

	httpServer := httptest.NewServer(mcpserver.NewHandler(registry))
	defer httpServer.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "hostinfo-test-client", Version: "9.9.9"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	defer session.Close()

	call, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "self_check", Arguments: map[string]interface{}{}})
	require.NoError(t, err)
	require.False(t, call.IsError)

	encoded, err := json.Marshal(call.StructuredContent)
	require.NoError(t, err)
	var report selfcheck.Report
	require.NoError(t, json.Unmarshal(encoded, &report))

	sessionItem := findReportItem(t, report, selfcheck.ItemHostSession)
	assert.Equal(t, health.StateReady, sessionItem.State)
	assert.Contains(t, sessionItem.Detail, "hostinfo-test-client 9.9.9")
	assert.Equal(t, health.StateReady, findReportItem(t, report, selfcheck.ItemHostToolVisibility).State)
}

func findReportItem(t *testing.T, report selfcheck.Report, name string) selfcheck.Item {
	t.Helper()
	for _, item := range report.Items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("report has no item %q", name)
	return selfcheck.Item{}
}

func toolByName(t *testing.T, tools *mcp.ListToolsResult, name string) *mcp.Tool {
	t.Helper()
	for _, tool := range tools.Tools {
		if tool.Name == name {
			return tool
		}
	}
	return nil
}

type stubReachProber struct{}

func (stubReachProber) CheckAll(_ context.Context, _ []string) []reachability.Result { return nil }
func (stubReachProber) Limits() reachability.Limits {
	return reachability.Limits{Timeout: time.Second, Concurrency: 1, MaxDomains: 5}
}

type apiKeyTransport struct {
	base   http.RoundTripper
	apiKey string
}

func (t apiKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-API-Key", t.apiKey)
	return t.base.RoundTrip(clone)
}

func TestMCPCheckReachabilityRequiresScanAndGetTaskIsOwnerScoped(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(skill.NewQuerySkill(&queryServiceSpy{}, nil))
	registry.Register(skill.NewReachabilitySkill(stubReachProber{}))

	km := auth.NewAPIKeyManager("")
	t.Cleanup(km.Stop)
	execKey1, err := km.GenerateAPIKey("exec-1", []string{string(auth.PermissionAPIExecute)}, time.Hour)
	require.NoError(t, err)
	execKey2, err := km.GenerateAPIKey("exec-2", []string{string(auth.PermissionAPIExecute)}, time.Hour)
	require.NoError(t, err)
	scanKey, err := km.GenerateAPIKey("scan", []string{string(auth.PermissionAPIExecute), string(auth.PermissionAPIScan)}, time.Hour)
	require.NoError(t, err)

	protected := auth.NewAuthMiddleware(km).RequireAPIKey(string(auth.PermissionAPIExecute))(mcpserver.NewHandler(registry))
	httpServer := httptest.NewServer(protected)
	defer httpServer.Close()

	connect := func(key string) *mcp.ClientSession {
		client := mcp.NewClient(&mcp.Implementation{Name: "auth-test", Version: "1.0.0"}, nil)
		sess, connErr := client.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint:             httpServer.URL,
			HTTPClient:           &http.Client{Transport: apiKeyTransport{base: http.DefaultTransport, apiKey: key}},
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
		require.NoError(t, connErr)
		t.Cleanup(func() { _ = sess.Close() })
		return sess
	}

	ctx := context.Background()
	execSess1 := connect(execKey1.Key)
	execSess2 := connect(execKey2.Key)
	scanSess := connect(scanKey.Key)

	deniedCall, err := execSess1.CallTool(ctx, &mcp.CallToolParams{
		Name:      "check_reachability",
		Arguments: map[string]interface{}{"domains": []string{"example.com"}},
	})
	require.NoError(t, err)
	assert.True(t, deniedCall.IsError, "api:execute key must not execute check_reachability")

	allowedCall, err := scanSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "check_reachability",
		Arguments: map[string]interface{}{"domains": []string{"example.com"}},
	})
	require.NoError(t, err)
	assert.False(t, allowedCall.IsError, "api:scan key should execute check_reachability")

	asyncCall, err := execSess1.CallTool(ctx, &mcp.CallToolParams{
		Name:      "query_assets",
		Arguments: map[string]interface{}{"query": "port=443", "engines": []string{"fofa"}, "async": true},
	})
	require.NoError(t, err)
	require.False(t, asyncCall.IsError)
	var started map[string]any
	encoded, err := json.Marshal(asyncCall.StructuredContent)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &started))
	taskID, _ := started["task_id"].(string)
	require.NotEmpty(t, taskID)

	ownerGet, err := execSess1.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_task",
		Arguments: map[string]interface{}{"task_id": taskID},
	})
	require.NoError(t, err)
	assert.False(t, ownerGet.IsError, "owner should read own async task")

	otherGet, err := execSess2.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_task",
		Arguments: map[string]interface{}{"task_id": taskID},
	})
	require.NoError(t, err)
	assert.True(t, otherGet.IsError, "different API key must not read another owner's task")

	// Async query_assets with active/verify_alive must still enforce api:scan.
	for _, args := range []map[string]interface{}{
		{"query": "port=443", "engines": []string{"fofa"}, "mode": "aggressive", "async": true},
		{"query": "port=443", "engines": []string{"fofa"}, "verify_alive": true, "async": true},
	} {
		deniedAsync, callErr := execSess1.CallTool(ctx, &mcp.CallToolParams{
			Name:      "query_assets",
			Arguments: args,
		})
		require.NoError(t, callErr)
		assert.True(t, deniedAsync.IsError, "async query_assets without api:scan must be rejected")
	}
}
