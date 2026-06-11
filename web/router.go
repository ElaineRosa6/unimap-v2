package web

import (
	"net/http"

	"github.com/gorilla/mux"
	v2 "github.com/ElaineRosa6/unimap-v2/web/api/v2"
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

	// 注册普通路由
	for _, route := range r.routes {
		mainMux.Handle(route.Pattern, route.Handler)
	}

	// 注册 v2 API 路由
	v2Handler := v2.NewHandler(r.server.v2QueryService, r.server)
	v2Handler.SetPDTools(r.server.pdTools)
	v2Handler.SetICPClient(r.server.icpClient)
	v2Mux := mux.NewRouter()
	v2Handler.RegisterRoutes(v2Mux, r.server.apiAuth)
	mainMux.Handle("/api/v2/", v2Mux)

	// 挂载 MCP Server 路由
	if r.server.mcpServer != nil {
		mainMux.Handle("/mcp/v1/", r.server.mcpServer.Handler())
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
