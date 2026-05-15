package web

import (
	"net/http"
	"path/filepath"

	"github.com/gorilla/mux"
	v2 "github.com/unimap-icp-hunter/project/web/api/v2"
)

// Route 定义路由
type Route struct {
	Name        string
	Method      string
	Pattern     string
	Handler     http.HandlerFunc
	RateLimited bool // 是否需要限流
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
	// 页面路由
	r.addRoute("index", "GET", "/", r.server.handleIndex, false)
	r.addRoute("scheduler", "GET", "/scheduler", r.server.handleSchedulerPage, false)

	// 登录/登出路由
	r.addRoute("login-page", "GET", "/login", r.server.handleLoginPage, false)
	r.addRoute("login-api", "POST", "/api/login", r.server.handleLoginAPI, true)
	r.addRoute("logout-api", "POST", "/api/logout", r.server.handleLogoutAPI, false)

	// API 路由 - 查询相关（限流）
	r.addRoute("health", "GET", "/health", r.server.handleHealth, false)
	r.addRoute("health-ready", "GET", "/health/ready", r.server.handleHealthReady, false)
	r.addRoute("health-live", "GET", "/health/live", r.server.handleHealthLive, false)
	r.addRoute("metrics", "GET", "/metrics", r.server.handleMetrics, false)
	r.addRoute("query", "GET", "/query", r.server.handleQuery, true)
	r.addRoute("api-query", "POST", "/api/query", r.server.handleAPIQuery, true)
	r.addRoute("query-status", "GET", "/api/query/status", r.server.handleQueryStatus, true)

	// API 路由 - Cookie 管理
	r.addRoute("cookies-save", "POST", "/api/cookies", r.server.handleSaveCookies, false)
	r.addRoute("cookies-verify", "POST", "/api/cookies/verify", r.server.handleVerifyCookies, false)
	r.addRoute("cookies-import", "POST", "/api/cookies/import", r.server.handleImportCookieJSON, false)
	r.addRoute("cookies-login-status", "GET", "/api/cookies/login-status", r.server.handleCookieLoginStatus, false)

	// API 路由 - CDP
	r.addRoute("cdp-status", "GET", "/api/cdp/status", r.server.handleCDPStatus, false)
	r.addRoute("cdp-connect", "POST", "/api/cdp/connect", r.server.handleCDPConnect, false)

	// API 路由 - WebSocket
	r.addRoute("websocket", "GET", "/api/ws", r.server.handleWebSocket, false)

	// API 路由 - 截图（限流）
	r.addRoute("screenshot", "POST", "/api/screenshot", r.server.handleScreenshot, true)
	r.addRoute("screenshot-engine", "GET", "/api/screenshot/search-engine", r.server.handleSearchEngineScreenshot, true)
	r.addRoute("screenshot-target", "POST", "/api/screenshot/target", r.server.handleTargetScreenshot, true)
	r.addRoute("screenshot-batch", "POST", "/api/screenshot/batch", r.server.handleBatchScreenshot, true)
	r.addRoute("screenshot-batch-urls", "POST", "/api/screenshot/batch-urls", r.server.handleBatchURLsScreenshot, true)
	r.addRoute("screenshot-batches", "GET", "/api/screenshot/batches", r.server.handleScreenshotBatches, false)
	r.addRoute("screenshot-batch-files", "GET", "/api/screenshot/batches/files", r.server.handleScreenshotBatchFiles, false)
	r.addRoute("screenshot-batch-delete", "DELETE", "/api/screenshot/batches/delete", r.server.handleScreenshotBatchDelete, false)
	r.addRoute("screenshot-file-delete", "DELETE", "/api/screenshot/file/delete", r.server.handleScreenshotFileDelete, false)
	r.addRoute("screenshot-file", "GET", "/screenshots/", r.server.handleScreenshotFile, false)
	r.addRoute("screenshot-bridge-health", "GET", "/api/screenshot/bridge/health", r.server.handleScreenshotBridgeHealth, false)
	r.addRoute("screenshot-bridge-status", "GET", "/api/screenshot/bridge/status", r.server.handleScreenshotBridgeStatus, false)
	r.addRoute("screenshot-bridge-pair", "POST", "/api/screenshot/bridge/pair", r.server.handleScreenshotBridgePair, false)
	r.addRoute("screenshot-bridge-token-rotate", "POST", "/api/screenshot/bridge/token/rotate", r.server.handleScreenshotBridgeRotateToken, false)
	r.addRoute("screenshot-bridge-task-next", "GET", "/api/screenshot/bridge/tasks/next", r.server.handleScreenshotBridgeTaskNext, false)
	r.addRoute("screenshot-bridge-mock-result", "POST", "/api/screenshot/bridge/mock/result", r.server.handleScreenshotBridgeMockResult, false)
	r.addRoute("screenshot-router-status", "GET", "/api/screenshot/router/status", r.server.handleScreenshotRouterStatus, false)
	r.addRoute("screenshot-set-mode", "POST", "/api/screenshot/set-mode", r.server.handleSetScreenshotMode, false)

	// API 路由 - 导入（限流）
	r.addRoute("import-urls", "POST", "/api/import/urls", r.server.handleImportURLs, true)
	r.addRoute("url-reachability", "POST", "/api/url/reachability", r.server.handleURLReachability, true)
	r.addRoute("url-port-scan", "POST", "/api/url/port-scan", r.server.handleURLPortScan, true)

	// API 路由 - Day15 分布式节点（首版）
	r.addRoute("node-register", "POST", "/api/nodes/register", r.server.handleNodeRegister, false)
	r.addRoute("node-heartbeat", "POST", "/api/nodes/heartbeat", r.server.handleNodeHeartbeat, false)
	r.addRoute("node-status", "GET", "/api/nodes/status", r.server.handleNodeStatus, false)
	r.addRoute("node-get", "GET", "/api/nodes/get", r.server.handleNodeGet, false)
	r.addRoute("node-deregister", "DELETE", "/api/nodes/deregister", r.server.handleNodeDeregister, false)
	r.addRoute("node-network-profile", "GET", "/api/nodes/network/profile", r.server.handleNodeNetworkProfile, false)
	r.addRoute("node-task-enqueue", "POST", "/api/nodes/task/enqueue", r.server.handleNodeTaskEnqueue, false)
	r.addRoute("node-task-claim", "POST", "/api/nodes/task/claim", r.server.handleNodeTaskClaim, false)
	r.addRoute("node-task-result", "POST", "/api/nodes/task/result", r.server.handleNodeTaskResult, false)
	r.addRoute("node-task-status", "GET", "/api/nodes/task/status", r.server.handleNodeTaskStatus, false)
	r.addRoute("node-task-get", "GET", "/api/nodes/task/get", r.server.handleNodeTaskGet, false)
	r.addRoute("node-task-delete", "DELETE", "/api/nodes/task/delete", r.server.handleNodeTaskDelete, false)

	// API 路由 - 定时任务
	r.addRoute("scheduler-tasks-list", "GET", "/api/scheduler/tasks", r.server.handleListTasks, false)
	r.addRoute("scheduler-task-get", "GET", "/api/scheduler/tasks/get", r.server.handleGetTask, false)
	r.addRoute("scheduler-task-create", "POST", "/api/scheduler/tasks/create", r.server.handleCreateTask, false)
	r.addRoute("scheduler-task-update", "POST", "/api/scheduler/tasks/update", r.server.handleUpdateTask, false)
	r.addRoute("scheduler-task-delete", "POST", "/api/scheduler/tasks/delete", r.server.handleDeleteTask, false)
	r.addRoute("scheduler-task-run", "POST", "/api/scheduler/tasks/run", r.server.handleRunTaskNow, false)
	r.addRoute("scheduler-task-enable", "POST", "/api/scheduler/tasks/enable", r.server.handleEnableTask, false)
	r.addRoute("scheduler-task-disable", "POST", "/api/scheduler/tasks/disable", r.server.handleDisableTask, false)
	r.addRoute("scheduler-history", "GET", "/api/scheduler/history", r.server.handleTaskHistory, false)
	// API 路由 - 篡改检测（限流）
	r.addRoute("tamper-check", "POST", "/api/tamper/check", r.server.handleTamperCheck, true)
	r.addRoute("tamper-baseline", "POST", "/api/tamper/baseline", r.server.handleTamperBaseline, true)
	r.addRoute("tamper-baseline-list", "GET", "/api/tamper/baseline/list", r.server.handleTamperBaselineList, false)
	r.addRoute("tamper-baseline-delete", "DELETE", "/api/tamper/baseline/delete", r.server.handleTamperBaselineDelete, false)
	r.addRoute("tamper-history", "GET", "/api/tamper/history", r.server.handleTamperHistory, false)
	r.addRoute("tamper-history-delete", "DELETE", "/api/tamper/history/delete", r.server.handleTamperHistoryDelete, false)

	// API 路由 - 数据备份
	r.addRoute("backup-create", "POST", "/api/backup/create", r.server.handleCreateBackup, false)
	r.addRoute("backup-list", "GET", "/api/backup/list", r.server.handleListBackups, false)

	// 创建主 mux
	mainMux := http.NewServeMux()

	// 注册普通路由
	for _, route := range r.routes {
		handler := http.Handler(route.Handler)

		// 如果需要限流，包装限流中间件
		if route.RateLimited {
			handler = rateLimitMiddleware(handler)
		}

		// API key auth — optional, enriches context with key info if valid key provided
		handler = r.server.apiAuth.OptionalAPIKey()(handler)

		mainMux.Handle(route.Pattern, handler)
	}

	// 静态文件服务
	staticDir := filepath.Join(r.server.webRoot, "static")
	mainMux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir(staticDir))))

	// 注册 v2 API 路由
	v2Handler := v2.NewHandler(r.server.v2QueryService, r.server)
	v2Mux := mux.NewRouter()
	v2Handler.RegisterRoutes(v2Mux)
	
	// 将 v2 API 路由挂载到主 mux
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

// GetRoutes 获取所有路由（用于调试/文档）
func (r *Router) GetRoutes() []Route {
	return r.routes
}
