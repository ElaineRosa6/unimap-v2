package web

import (
	"net/http"

	documents "github.com/ElaineRosa6/unimap-v2/docs"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	v2 "github.com/ElaineRosa6/unimap-v2/web/api/v2"
	"github.com/gorilla/mux"
)

// Route 定义路由
type Route struct {
	Name        string
	Method      string
	Pattern     string
	Handler     http.HandlerFunc
	RateLimited bool
}

// Router 路由管理器
type Router struct {
	routes []Route
	server *Server
}

// NewRouter 创建路由管理器
func NewRouter(s *Server) *Router {
	return &Router{
		routes: make([]Route, 0),
		server: s,
	}
}

// RegisterRoutes 注册所有路由
func (r *Router) RegisterRoutes() http.Handler {
	// 健康检查
	r.addRoute("health", "GET", "/health", r.server.handleHealth, false)

	// 创建主 mux
	mainMux := http.NewServeMux()
	mainMux.HandleFunc("/openapi.yaml", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(documents.OpenAPI)
	})

	// 注册普通路由
	for _, route := range r.routes {
		mainMux.Handle(route.Pattern, route.Handler)
	}

	// 注册 v2 API 路由
	v2Handler := v2.NewHandler(r.server.v2QueryService, r.server)
	v2Handler.SetPDTools(r.server.pdTools)
	v2Handler.SetICPClient(r.server.icpClient)
	v2Handler.SetFengniaoClient(r.server.fengniaoClient)
	v2Handler.SetRegistry(r.server.engineRegistry)
	v2Handler.SetCredentialManager(r.server.credentialManager)
	v2Mux := mux.NewRouter()
	v2Handler.RegisterRoutes(v2Mux, r.server.apiAuth)
	mainMux.Handle("/api/v2/", v2Mux)

	// 挂载 Skill API 路由（/skill/v1/ 为主，/mcp/v1/ 向后兼容）
	// Skill API 使用与 v2 API 相同的 API Key 认证
	if r.server.skillAPI != nil {
		var skillHandler http.Handler = r.server.skillAPI.Handler()
		if r.server.apiAuth != nil {
			skillHandler = r.server.apiAuth.RequireAPIKey(string(auth.PermissionAPIExecute))(skillHandler)
		}
		mainMux.Handle("/skill/v1/", skillHandler)
		mainMux.Handle("/mcp/v1/", skillHandler)
	}

	// Standard MCP Streamable HTTP lives at /mcp. Keep it separate from the
	// custom Skill REST API and its legacy /mcp/v1/ compatibility alias.
	if r.server.mcpHandler != nil {
		var mcpHandler http.Handler = r.server.mcpHandler
		if r.server.apiAuth != nil {
			mcpHandler = r.server.apiAuth.RequireAPIKey(string(auth.PermissionAPIExecute))(mcpHandler)
		}
		mainMux.Handle("/mcp", mcpHandler)
	}

	return mainMux
}

// addRoute 添加路由
func (r *Router) addRoute(name, method, pattern string, handler http.HandlerFunc, rateLimited bool) {
	r.routes = append(r.routes, Route{
		Name:        name,
		Method:      method,
		Pattern:     pattern,
		Handler:     handler,
		RateLimited: rateLimited,
	})
}

// GetRoutes 获取所有路由
func (r *Router) GetRoutes() []Route {
	return r.routes
}
