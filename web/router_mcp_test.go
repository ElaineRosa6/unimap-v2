package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiKeyRoundTripper struct {
	base http.RoundTripper
	key  string
}

func (t apiKeyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-API-Key", t.key)
	return t.base.RoundTrip(clone)
}

func newMCPRouteHandler(t *testing.T, keyManager *auth.APIKeyManager) http.Handler {
	t.Helper()
	registry := engine.NewEngineRegistry()
	skillRegistry := skill.NewSkillRegistry()
	skillRegistry.Register(skill.NewEngineSkill(registry))

	skillAPI := skill.NewSkillAPIServer(skillRegistry)
	skillAPI.RegisterRoutes()
	server := &Server{
		v2QueryService: service.NewV2QueryService(registry),
		apiAuth:        auth.NewAuthMiddleware(keyManager),
		apiKeyManager:  keyManager,
		skillAPI:       skillAPI,
		mcpHandler:     mcpserver.NewHandler(skillRegistry),
		engineRegistry: registry,
		startTime:      time.Now(),
	}

	return NewRouter(server).RegisterRoutes()
}

func TestMCPRouteUsesExecutePermissionAndKeepsLegacySkillRoute(t *testing.T) {
	keyManager := auth.NewAPIKeyManager("")
	t.Cleanup(keyManager.Stop)
	readKey, err := keyManager.GenerateAPIKey("read", []string{string(auth.PermissionAPIRead)}, time.Hour)
	require.NoError(t, err)
	executeKey, err := keyManager.GenerateAPIKey("execute", []string{string(auth.PermissionAPIExecute)}, time.Hour)
	require.NoError(t, err)

	handler := newMCPRouteHandler(t, keyManager)
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()

	readClient := mcp.NewClient(&mcp.Implementation{Name: "read-client", Version: "test"}, nil)
	_, err = readClient.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: apiKeyRoundTripper{base: http.DefaultTransport, key: readKey.Key}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	assert.Error(t, err, "read-only keys must not initialize the MCP execution endpoint")

	executeClient := mcp.NewClient(&mcp.Implementation{Name: "execute-client", Version: "test"}, nil)
	session, err := executeClient.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: apiKeyRoundTripper{base: http.DefaultTransport, key: executeKey.Key}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	defer session.Close()

	tools, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	// 技能工具 + 传输层自带的 get_task（异步读结果的入口）。
	require.Len(t, tools.Tools, 2)
	names := []string{tools.Tools[0].Name, tools.Tools[1].Name}
	assert.Contains(t, names, "get_engine_info")
	assert.Contains(t, names, "get_task")

	legacyReq := httptest.NewRequest(http.MethodGet, "/mcp/v1/tools", nil)
	legacyReq.Header.Set("X-API-Key", executeKey.Key)
	legacyRec := httptest.NewRecorder()
	handler.ServeHTTP(legacyRec, legacyReq)
	assert.Equal(t, http.StatusOK, legacyRec.Code)

	skillReq := httptest.NewRequest(http.MethodGet, "/skill/v1/tools", nil)
	skillReq.Header.Set("X-API-Key", executeKey.Key)
	skillRec := httptest.NewRecorder()
	handler.ServeHTTP(skillRec, skillReq)
	assert.Equal(t, http.StatusOK, skillRec.Code)
}
