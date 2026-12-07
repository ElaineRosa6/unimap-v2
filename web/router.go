package web

import (
	"net/http"

	documents "github.com/ElaineRosa6/unimap-v2/docs"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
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
	// v2Patterns 是 v2 子路由实际注册过的路径模板。
	// 它存在的唯一目的是让"文档里的 path"和"代码里的路由"能被同一条测试对上，
	// 而不是靠人肉比对 openapi.yaml。
	v2Patterns []string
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
	// 探测参数同样只能在这两个拥有方上设：端口验证器是 Handler 建的，可达性探测器
	// 由 Server 建好传进来（Skill 那边用的是同一个）。不设就停在硬编码值上。
	v2Handler.SetVerifierOptions(skillruntime.ConfiguredVerifierOptions(r.server.config))
	v2Handler.SetReachabilityProber(r.server.reachProber)
	// 异步任务的两个旋钮只能在 Handler 上设（管理器是它建的），所以在这里从配置
	// 灌进去：不灌就永远停在硬编码的 200 个任务 / 5 分钟。
	v2Handler.SetAsyncQueryLimits(
		skillruntime.ConfiguredAsyncQueryMaxTasks(r.server.config),
		skillruntime.ConfiguredAsyncQueryTimeout(r.server.config),
	)
	v2Mux := mux.NewRouter()
	v2Handler.RegisterRoutes(v2Mux, r.server.apiAuth)
	// 记下真实注册的模板：Subrouter 本身没有模板（PathPrefix("")），Walk 会跳过，
	// 所以这里拿到的就是能被请求命中的那些路径。
	_ = v2Mux.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		// 没有方法绑定的路由是 Subrouter 的父节点（PathPrefix("")），
		// 它们本身不是可命中的端点，收进来只会让契约比对报假失败。
		methods, _ := route.GetMethods()
		if len(methods) == 0 {
			return nil
		}
		if template, err := route.GetPathTemplate(); err == nil {
			r.v2Patterns = append(r.v2Patterns, template)
		}
		return nil
	})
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
// V2Patterns 返回 v2 子路由注册过的路径模板（含 /api/v2 前缀）。
func (r *Router) V2Patterns() []string {
	out := make([]string, len(r.v2Patterns))
	copy(out, r.v2Patterns)
	return out
}

// StaticPatterns 返回主 mux 上手工挂载的路径（健康检查、文档、Skill REST、MCP）。
func (r *Router) StaticPatterns() []string {
	return []string{"/health", "/openapi.yaml", "/skill/v1/", "/mcp/v1/", "/mcp"}
}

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
