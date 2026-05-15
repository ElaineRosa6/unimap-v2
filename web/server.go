package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"html/template"
	"time"

	"github.com/gorilla/websocket"
	"github.com/unimap-icp-hunter/project/internal/adapter"
	"github.com/unimap-icp-hunter/project/internal/alerting"
	"github.com/unimap-icp-hunter/project/internal/auth"
	"github.com/unimap-icp-hunter/project/internal/config"
	"github.com/unimap-icp-hunter/project/internal/distributed"
	"github.com/unimap-icp-hunter/project/internal/engine"
	"github.com/unimap-icp-hunter/project/internal/logger"
	"github.com/unimap-icp-hunter/project/internal/metrics"
	"github.com/unimap-icp-hunter/project/internal/model"
	"github.com/unimap-icp-hunter/project/internal/proxypool"
	"github.com/unimap-icp-hunter/project/internal/requestid"
	"github.com/unimap-icp-hunter/project/internal/scheduler"
	"github.com/unimap-icp-hunter/project/internal/screenshot"
	"github.com/unimap-icp-hunter/project/internal/service"
	"github.com/unimap-icp-hunter/project/internal/skill"
)

// 查询状态
type QueryStatus struct {
	ID         string
	Query      string
	Engines    []string
	Status     string
	Progress   float64
	Results    []model.UnifiedAsset
	TotalCount int
	Errors     []string
	StartTime  time.Time
	EndTime    time.Time
}

type browserQueryOutcome = service.BrowserQueryOutcome

type managedConn struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

// browserBackendAdapter adapts screenshot.Provider to adapter.BrowserQueryBackend.
type browserBackendAdapter struct {
	provider screenshot.Provider
}

func (a *browserBackendAdapter) CollectSearchEngineResult(ctx context.Context, engine, query, queryID string) ([]screenshot.CollectResult, error) {
	if a.provider == nil {
		return nil, fmt.Errorf("browser backend not initialized")
	}
	return a.provider.CollectSearchEngineResult(ctx, engine, query, queryID)
}

// WebSocket连接管理器
type ConnectionManager struct {
	connections map[string]*managedConn
	mutex       sync.RWMutex
}

// Server Web服务器
type Server struct {
	port             int
	httpServer       *http.Server
	templates        *template.Template
	service          *service.UnifiedService
	queryApp         *service.QueryAppService
	monitorApp       *service.MonitorAppService
	tamperApp        *service.TamperAppService
	screenshotApp    *service.ScreenshotAppService
	orchestrator     *adapter.EngineOrchestrator
	upgrader         websocket.Upgrader
	connManager      *ConnectionManager
	queryStatus      map[string]*QueryStatus
	queryMutex       sync.RWMutex
	configMutex      sync.Mutex
	webRoot          string
	staticVersion    string
	screenshotMgr    *screenshot.Manager
	screenshotRouter *screenshot.ScreenshotRouter
	config           *config.Config
	configManager    *config.Manager
	chromeCmd        *os.Process
	chromeCmdMu      sync.Mutex
	bridge           *BridgeState
	proxyPool        *proxypool.Pool
	distributed      *DistributedState
	scheduler        *scheduler.Scheduler
	v2QueryService   *service.V2QueryService
	apiAuth          *auth.AuthMiddleware
	mcpServer        *skill.MCPServer
	shutdownCtx      context.Context
	shutdownCancel   context.CancelFunc
	queryWG          sync.WaitGroup
	startTime        time.Time
}

// NewServer 创建Web服务器
func NewServer(port int, unifiedSvc *service.UnifiedService, orchestrator *adapter.EngineOrchestrator, cfg *config.Config, cfgManager *config.Manager) (*Server, error) {
	// 创建模板函数映射
	funcMap := template.FuncMap{
		"mul": func(a, b float64) float64 {

			return a * b
		},
		"div": func(a, b float64) float64 {
			if b == 0 {
				return 0
			}
			return a / b
		},
		"float": func(a int) float64 {
			return float64(a)
		},
		"join": func(elems []string, sep string) string {
			return strings.Join(elems, sep)
		},
		"dict": func(values ...interface{}) (map[string]interface{}, error) {
			if len(values)%2 != 0 {
				return nil, fmt.Errorf("invalid dict call: odd number of arguments")
			}
			dict := make(map[string]interface{}, len(values)/2)
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict keys must be strings, got %T", values[i])
				}
				dict[key] = values[i+1]
			}
			return dict, nil
		},
	}

	webRoot, err := resolveWebRoot()
	if err != nil {
		return nil, err
	}

	// 创建模板并添加自定义函数
	tmpl := template.New("").Funcs(funcMap)
	templates, err := tmpl.ParseGlob(filepath.Join(webRoot, "templates", "*.html"))
	if err != nil {
		return nil, fmt.Errorf("failed to parse templates from %s: %w", webRoot, err)
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			return isOriginAllowed(r.Header.Get("Origin"), r.Host, allowedOriginsFromConfig(cfg))
		},
	}

	// 初始化引擎注册表（v2）
	engineRegistry := engine.NewEngineRegistry()

	// 注册各引擎适配器
	if cfg.Engines.Fofa.Enabled {
		fofaAdapter := engine.NewFofaAdapter(cfg.Engines.Fofa.APIKey, cfg.Engines.Fofa.Email)
		engineRegistry.Register("fofa", fofaAdapter)
	}
	if cfg.Engines.Hunter.Enabled {
		hunterAdapter := engine.NewHunterAdapter(cfg.Engines.Hunter.APIKey)
		engineRegistry.Register("hunter", hunterAdapter)
	}
	if cfg.Engines.Quake.Enabled {
		quakeAdapter := engine.NewQuakeAdapter(cfg.Engines.Quake.APIKey)
		engineRegistry.Register("quake", quakeAdapter)
	}
	if cfg.Engines.Zoomeye.Enabled {
		zoomeyeAdapter := engine.NewZoomEyeAdapter(cfg.Engines.Zoomeye.APIKey)
		engineRegistry.Register("zoomeye", zoomeyeAdapter)
	}
	if cfg.Engines.Shodan.Enabled {
		shodanAdapter := engine.NewShodanAdapter(cfg.Engines.Shodan.APIKey)
		engineRegistry.Register("shodan", shodanAdapter)
	}

	// 初始化截图管理器
	var screenshotMgr *screenshot.Manager
	if cfg != nil && cfg.Screenshot.Enabled {
		headless := true
		if cfg.Screenshot.Headless != nil {
			headless = *cfg.Screenshot.Headless
		}

		// 检查配置的远程调试URL是否可用，不可用则清空
		remoteDebugURL := cfg.Screenshot.ChromeRemoteDebugURL
		if remoteDebugURL != "" && !isRemoteDebuggerAvailable(remoteDebugURL) {
			logger.Warnf("Configured remote debugger not available at %s, will use local Chrome", remoteDebugURL)
			remoteDebugURL = ""
		}

		screenshotCfg := screenshot.Config{
			BaseDir:        cfg.Screenshot.BaseDir,
			ChromePath:     cfg.Screenshot.ChromePath,
			ProxyServer:    cfg.Screenshot.ProxyServer,
			UserDataDir:    cfg.Screenshot.ChromeUserDataDir,
			ProfileDir:     cfg.Screenshot.ChromeProfileDir,
			RemoteDebugURL: remoteDebugURL,
			Headless:       headless,
			Timeout:        time.Duration(cfg.Screenshot.Timeout) * time.Second,
			WindowWidth:    cfg.Screenshot.WindowWidth,
			WindowHeight:   cfg.Screenshot.WindowHeight,
			WaitTime:       time.Duration(cfg.Screenshot.WaitTime) * time.Millisecond,
		}
		screenshotMgr = screenshot.NewManager(screenshotCfg)

		// 加载各引擎的Cookie
		if cfg.Engines.Fofa.Enabled && len(cfg.Engines.Fofa.Cookies) > 0 {
			fofaCookies := convertConfigCookies(cfg.Engines.Fofa.Cookies)
			screenshotMgr.SetCookies("fofa", fofaCookies)
		}
		if cfg.Engines.Hunter.Enabled && len(cfg.Engines.Hunter.Cookies) > 0 {
			hunterCookies := convertConfigCookies(cfg.Engines.Hunter.Cookies)
			screenshotMgr.SetCookies("hunter", hunterCookies)
		}
		if cfg.Engines.Quake.Enabled && len(cfg.Engines.Quake.Cookies) > 0 {
			quakeCookies := convertConfigCookies(cfg.Engines.Quake.Cookies)
			screenshotMgr.SetCookies("quake", quakeCookies)
		}
		if cfg.Engines.Zoomeye.Enabled && len(cfg.Engines.Zoomeye.Cookies) > 0 {
			zoomeyeCookies := convertConfigCookies(cfg.Engines.Zoomeye.Cookies)
			screenshotMgr.SetCookies("zoomeye", zoomeyeCookies)
		}

		logger.Infof("Screenshot manager initialized with base dir: %s", cfg.Screenshot.BaseDir)
	}

	// 解析截图基础目录
	screenshotBaseDir := "./screenshots"
	if cfg != nil && strings.TrimSpace(cfg.Screenshot.BaseDir) != "" {
		screenshotBaseDir = strings.TrimSpace(cfg.Screenshot.BaseDir)
	}

	var screenshotProvider screenshot.Provider
	if screenshotMgr != nil {
		screenshotProvider = screenshot.NewCDPProvider(screenshotMgr)
	}

	screenshotApp := service.NewScreenshotAppServiceWithProvider(screenshotBaseDir, screenshotProvider)
	if cfg != nil {
		screenshotApp.SetEngine(cfg.Screenshot.Engine)
		screenshotApp.SetFallbackToCDP(cfg.Screenshot.Extension.FallbackToCDP)
	}

	var proxyPool *proxypool.Pool
	if cfg != nil {
		proxyPool = proxypool.NewPool(proxypool.Config{
			Enabled:             cfg.Network.ProxyPool.Enabled,
			Proxies:             cfg.Network.ProxyPool.Proxies,
			FailureThreshold:    cfg.Network.ProxyPool.FailureThreshold,
			Cooldown:            time.Duration(cfg.Network.ProxyPool.CooldownSeconds) * time.Second,
			AllowDirectFallback: cfg.Network.ProxyPool.AllowDirectFallback,
		})
		if proxyPool.Enabled() {
			logger.Infof("Proxy pool enabled: %d proxies, strategy=%s", len(proxyPool.Proxies()), cfg.Network.ProxyPool.Strategy)
		}
	}

	heartbeatTimeout := 30 * time.Second
	maxReassign := 1
	if cfg != nil {
		heartbeatTimeout = time.Duration(cfg.Distributed.HeartbeatTimeoutSeconds) * time.Second
		if heartbeatTimeout <= 0 {
			heartbeatTimeout = 30 * time.Second
		}
		maxReassign = cfg.Distributed.MaxReassignAttempts
	}

	nodeRegistry := distributed.NewRegistry(heartbeatTimeout)
	nodeTaskQueue := distributed.NewTaskQueueWithPath("./data/distributed_tasks.json")
	nodeRegistry.SetTaskQueue(nodeTaskQueue)
	nodeTaskQueue.SetDefaultMaxReassign(maxReassign)

	// 初始化分布式调度器
	if cfg != nil && cfg.Distributed.Scheduler.Strategy != "" {
		strategy := distributed.SchedulerStrategy(cfg.Distributed.Scheduler.Strategy)
		scheduler := distributed.NewSchedulerFromStrategy(strategy)
		nodeTaskQueue.SetScheduler(scheduler)
	}

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	// 初始化告警管理器（仅用于 tamperApp 构造参数）
	alertManager := alerting.NewManager()

	// 注册日志告警渠道
	logChannel := alerting.NewLogChannel(true)
	alertManager.RegisterChannel(logChannel)

	// 注册 Webhook 告警渠道（从配置读取）
	if cfg != nil && cfg.Alerting.Webhook.Enabled && cfg.Alerting.Webhook.URL != "" {
		headers := make(map[string]string)
		if cfg.Alerting.Webhook.AuthToken != "" {
			headers["Authorization"] = "Bearer " + cfg.Alerting.Webhook.AuthToken
		}
		webhookChannel := alerting.NewWebhookChannel(cfg.Alerting.Webhook.URL, headers, true)
		alertManager.RegisterChannel(webhookChannel)
	}

	// 创建 V2 查询服务
	v2QueryService := service.NewV2QueryService(engineRegistry)

	// 初始化 MCP Server
	skillRegistry := skill.NewSkillRegistry()
	querySvcAdapter := &queryServiceAdapter{svc: v2QueryService}
	quotaMgrAdapter := &quotaManagerAdapter{registry: engineRegistry}
	engineRegAdapter := &engineRegistryAdapter{registry: engineRegistry}
	skillRegistry.Register(skill.NewQuerySkill(querySvcAdapter, quotaMgrAdapter))
	skillRegistry.Register(skill.NewQuotaSkill(quotaMgrAdapter, engineRegAdapter))
	skillRegistry.Register(skill.NewEngineSkill(engineRegAdapter))
	mcpServer := skill.NewMCPServer(skillRegistry)
	mcpServer.RegisterRoutes()

	srv := &Server{
		port:          port,
		templates:     templates,
		service:       unifiedSvc,
		queryApp:      service.NewQueryAppService(unifiedSvc, orchestrator),
		monitorApp:    service.NewMonitorAppService(proxyPool),
		tamperApp:     service.NewTamperAppService("./hash_store", alertManager),
		screenshotApp: screenshotApp,
		orchestrator:  orchestrator,
		upgrader:      upgrader,
		connManager:   &ConnectionManager{connections: make(map[string]*managedConn)},
		queryStatus:   make(map[string]*QueryStatus),
		webRoot:       webRoot,
		staticVersion: strconv.FormatInt(time.Now().Unix(), 10),
		screenshotMgr: screenshotMgr,
		config:        cfg,
		configManager: cfgManager,
		bridge: &BridgeState{
			Tokens:         make(map[string]int64),
			LastSeen:       make(map[string]int64),
			CallbackNonces: make(map[string]int64),
		},
		proxyPool: proxyPool,
		distributed: &DistributedState{
			NodeRegistry:  nodeRegistry,
			NodeTaskQueue: nodeTaskQueue,
		},
		v2QueryService: v2QueryService,
		mcpServer:      mcpServer,
		apiAuth:        auth.NewAuthMiddleware(auth.NewAPIKeyManager("./data/api_keys.json")),
		shutdownCtx:    shutdownCtx,
		shutdownCancel: shutdownCancel,
		startTime:      time.Now(),
	}

	// 初始化定时任务调度器
	maxHistory := 500
	if cfg != nil && cfg.Scheduler.MaxHistory > 0 {
		maxHistory = cfg.Scheduler.MaxHistory
	}
	storePath := "./data/scheduler_tasks.json"
	historyPath := "./data/scheduler_history.json"
	sched := scheduler.NewScheduler(storePath, historyPath, maxHistory)

	// 注册8种任务处理器
	sched.RegisterHandler(scheduler.NewQueryRunner(srv.queryApp))
	sched.RegisterHandler(scheduler.NewSearchScreenshotRunner(screenshotApp, screenshotMgr))
	sched.RegisterHandler(scheduler.NewBatchScreenshotRunner(screenshotApp, screenshotMgr))
	sched.RegisterHandler(scheduler.NewTamperCheckRunner(srv.tamperApp, nil))
	sched.RegisterHandler(scheduler.NewURLReachabilityRunner(srv.monitorApp))
	sched.RegisterHandler(scheduler.NewCookieVerifyRunner(screenshotApp, screenshotMgr))
	sched.RegisterHandler(scheduler.NewLoginStatusCheckRunner(screenshotMgr))
	sched.RegisterHandler(scheduler.NewDistributedSubmitRunner(nodeTaskQueue))

	// 注册中优先级 Runner (ST-09 ~ ST-16)
	sched.RegisterHandler(scheduler.NewExportRunner(srv.queryApp, orchestrator, "./data/exports"))
	sched.RegisterHandler(scheduler.NewPortScanRunner(srv.monitorApp))
	sched.RegisterHandler(scheduler.NewScreenshotCleanupRunner(screenshotApp, 30))
	sched.RegisterHandler(scheduler.NewTamperCleanupRunner(srv.tamperApp, 90))
	sched.RegisterHandler(scheduler.NewQuotaMonitorRunner(orchestrator, 10))
	sched.RegisterHandler(scheduler.NewAlertSummaryRunner(alertManager))
	sched.RegisterHandler(scheduler.NewBaselineRefreshRunner(srv.tamperApp))
	sched.RegisterHandler(scheduler.NewURLImportRunner("./data/imports"))

	// 注册低优先级 Runner (ST-17 ~ ST-20)
	sched.RegisterHandler(scheduler.NewPluginHealthRunner(unifiedSvc))
	sched.RegisterHandler(scheduler.NewBridgeTokenRotateRunner(nil)) // bridge service may be nil
	sched.RegisterHandler(scheduler.NewAlertSilenceRunner(alertManager))
	sched.RegisterHandler(scheduler.NewCacheWarmupRunner())

	// 加载持久化的任务
	if err := sched.Load(); err != nil {
		logger.Warnf("Failed to load scheduled tasks: %v", err)
	}

	srv.scheduler = sched

	// 截图模式初始化
	screenshotMode := "cdp"
	if cfg != nil {
		screenshotMode = strings.ToLower(strings.TrimSpace(cfg.Screenshot.Mode))
		if screenshotMode == "" {
			screenshotMode = "cdp"
		}
	}

	if screenshotMode == "auto" {
		// 双模式高可用：确保 CDP provider 存在
		cdpProvider := screenshotProvider
		if cdpProvider == nil && screenshotMgr != nil {
			cdpProvider = screenshot.NewCDPProvider(screenshotMgr)
		}

		// 始终创建 BridgeService
		extMaxConcurrency := 5
		extTaskTimeout := 30
		if cfg != nil {
			extMaxConcurrency = cfg.Screenshot.Extension.MaxConcurrency
			extTaskTimeout = cfg.Screenshot.Extension.TaskTimeoutSeconds
		}
		mockClient := newBridgeMockClient()
		bridgeSvc := screenshot.NewBridgeService(mockClient, extMaxConcurrency, time.Duration(extTaskTimeout)*time.Second)
		bridgeSvc.Start(shutdownCtx)
		srv.bridge.Mock = mockClient
		srv.bridge.Service = bridgeSvc
		screenshotApp.SetBridgeService(bridgeSvc)

		// 创建 ScreenshotRouter
		fallback := true
		priority := screenshot.ScreenshotMode("cdp")
		if cfg != nil {
			if cfg.Screenshot.Fallback != nil {
				fallback = *cfg.Screenshot.Fallback
			}
			priority = screenshot.ScreenshotMode(strings.ToLower(strings.TrimSpace(cfg.Screenshot.Priority)))
			if priority == "" {
				priority = screenshot.ModeCDP
			}
		}

		routerCfg := screenshot.RouterConfig{
			Priority:      priority,
			Fallback:      fallback,
			ProbeInterval: 30 * time.Second,
			ProbeTimeout:  5 * time.Second,
		}

		router := screenshot.NewScreenshotRouter(routerCfg, cdpProvider, bridgeSvc, screenshotMgr)
		router.SetMetricsHooks(
			func(from, to screenshot.ScreenshotMode) {
				metrics.IncScreenshotModeSwitch(string(from), string(to))
			},
			func(mode string, healthy bool) {
				metrics.IncScreenshotHealthCheck(mode, healthy)
			},
		)
		router.Start(shutdownCtx)
		srv.screenshotRouter = router

		// Wire browser backend to WebOnly adapters so engines without API keys
		// can collect structured results via browser DOM extraction.
		if unifiedSvc != nil && srv.screenshotRouter != nil {
			unifiedSvc.SetWebOnlyBrowserBackend(&browserBackendAdapter{provider: srv.screenshotRouter})
		}

		logger.Infof("Screenshot router initialized: mode=auto, priority=%s, fallback=%v", priority, fallback)
	} else if cfg != nil && strings.EqualFold(strings.TrimSpace(cfg.Screenshot.Engine), "extension") {
		// 传统 extension 单模式
		mockClient := newBridgeMockClient()
		bridgeSvc := screenshot.NewBridgeService(mockClient, cfg.Screenshot.Extension.MaxConcurrency, time.Duration(cfg.Screenshot.Extension.TaskTimeoutSeconds)*time.Second)
		bridgeSvc.Start(context.Background())
		srv.bridge.Mock = mockClient
		srv.bridge.Service = bridgeSvc
		screenshotApp.SetBridgeService(bridgeSvc)

		// Wire browser backend for WebOnly adapters in extension-only mode
		if unifiedSvc != nil && screenshotMgr != nil {
			extProvider := screenshot.NewExtensionProvider(bridgeSvc, screenshotMgr)
			unifiedSvc.SetWebOnlyBrowserBackend(&browserBackendAdapter{provider: extProvider})
		}
	}

	return srv, nil
}

// convertConfigCookies 转换配置Cookie到截图管理器Cookie
func convertConfigCookies(cfgCookies []config.Cookie) []screenshot.Cookie {
	cookies := make([]screenshot.Cookie, len(cfgCookies))
	for i, c := range cfgCookies {
		cookies[i] = screenshot.Cookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   c.Domain,
			Path:     c.Path,
			HTTPOnly: c.HTTPOnly,
			Secure:   c.Secure,
		}
	}
	return cookies
}

func resolveWebRoot() (string, error) {
	if env := strings.TrimSpace(os.Getenv("UNIMAP_WEB_ROOT")); env != "" {
		if ok := isWebRoot(env); ok {
			return env, nil
		}
		return "", fmt.Errorf("UNIMAP_WEB_ROOT=%s is not a valid web root", env)
	}

	exePath, _ := os.Executable()
	exeDir := ""
	if exePath != "" {
		exeDir = filepath.Dir(exePath)
	}

	candidates := []string{
		filepath.Join(".", "web"),
	}
	if exeDir != "" {
		candidates = append(candidates,
			filepath.Join(exeDir, "web"),
			filepath.Join(exeDir, "..", "web"),
		)
	}

	for _, c := range candidates {
		if ok := isWebRoot(c); ok {
			return c, nil
		}
	}

	return "", fmt.Errorf("unable to locate web root; set UNIMAP_WEB_ROOT or run from project root")
}

func isWebRoot(dir string) bool {
	tmplDir := filepath.Join(dir, "templates")
	staticDir := filepath.Join(dir, "static")
	if st, err := os.Stat(tmplDir); err != nil || !st.IsDir() {
		return false
	}
	if st, err := os.Stat(staticDir); err != nil || !st.IsDir() {
		return false
	}
	return true
}

type cspNonceKey struct{}

func cspNonceFromContext(ctx context.Context) string {
	if v := ctx.Value(cspNonceKey{}); v != nil {
		return v.(string)
	}
	return ""
}

func generateCSPNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// securityMiddleware 添加安全响应头的中间件
func securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := generateCSPNonce()
		ctx := context.WithValue(r.Context(), cspNonceKey{}, nonce)
		r = r.WithContext(ctx)

		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-XSS-Protection", "0")
		w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		w.Header().Set("Content-Security-Policy",
			fmt.Sprintf("default-src 'self'; script-src 'self' 'nonce-%s'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self';", nonce))
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")

		next.ServeHTTP(w, r)
	})
}

// Start 启动Web服务器
func (s *Server) Start() error {
	// 使用统一路由注册
	router := NewRouter(s)
	mux := router.RegisterRoutes()

	rateLimitEnabled := true
	if s.config != nil {
		rateLimitEnabled = s.config.Web.RateLimit.Enabled
	}
	SetRateLimitEnabled(rateLimitEnabled)
	if rateLimitEnabled && s.config != nil {
		SetRateLimitConfig(s.config.Web.RateLimit.RequestsPerWindow, time.Duration(s.config.Web.RateLimit.WindowSeconds)*time.Second)
	}

	maxBodyBytes := int64(10 * 1024 * 1024)
	if s.config != nil && s.config.Web.RequestLimits.MaxBodyBytes > 0 {
		maxBodyBytes = s.config.Web.RequestLimits.MaxBodyBytes
	}

	allowedOrigins := allowedOriginsFromConfig(s.config)
	allowedMethods := []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	allowedHeaders := []string{"Content-Type", "Authorization", "X-Admin-Token", "X-Requested-With", "X-WebSocket-Token", requestid.HeaderName}
	exposedHeaders := []string{requestid.HeaderName}
	allowCredentials := true
	maxAge := 600
	if s.config != nil {
		if len(s.config.Web.CORS.AllowedMethods) > 0 {
			allowedMethods = s.config.Web.CORS.AllowedMethods
		}
		if len(s.config.Web.CORS.AllowedHeaders) > 0 {
			allowedHeaders = s.config.Web.CORS.AllowedHeaders
		}
		if len(s.config.Web.CORS.ExposedHeaders) > 0 {
			exposedHeaders = s.config.Web.CORS.ExposedHeaders
		}
		allowCredentials = s.config.Web.CORS.AllowCredentials
		if s.config.Web.CORS.MaxAge > 0 {
			maxAge = s.config.Web.CORS.MaxAge
		}
	}

	handler := securityMiddleware(mux)
	handler = requestIDMiddleware(handler)
	handler = requestSizeLimitMiddleware(maxBodyBytes)(handler)
	handler = corsMiddleware(allowedOrigins, allowedMethods, allowedHeaders, exposedHeaders, allowCredentials, maxAge)(handler)

	// Auth middleware — always enabled when auth.enabled is true (auto-generates token if needed)
	if s.config != nil && s.config.Web.Auth.Enabled {
		handler = s.adminAuthMiddleware()(handler)
		logger.Infof("Web auth enabled: admin token authentication active")
	} else {
		bindAddr := s.bindAddr()
		if bindAddr != "127.0.0.1" && bindAddr != "localhost" {
			logger.Warnf("⚠️  WARNING: Admin auth is DISABLED and server is bound to %s (non-loopback). All API endpoints are publicly accessible!", bindAddr)
		}
	}

	handler = metricsMiddleware(handler)
	handler = auditMiddleware(handler)

	rootHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isWebSocket := strings.Contains(r.Header.Get("Connection"), "Upgrade") &&
			strings.EqualFold(r.Header.Get("Upgrade"), "websocket")

		if isWebSocket && r.URL.Path == "/api/ws" {
			// WebSocket auth: cookie → query param → header
			if s.adminToken() != "" && !s.isPublicPath(r.URL.Path) {
				token := s.getSessionToken(r)
				if token == "" {
					token = r.URL.Query().Get("token")
				}
				if token == "" {
					token = r.Header.Get("X-Admin-Token")
				}
				if token == "" {
					token = extractBearerToken(r.Header.Get("Authorization"))
				}
				if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.adminToken())) != 1 {
					writeJSON(w, http.StatusUnauthorized, map[string]string{
						"error": "unauthorized: valid admin token required",
					})
					return
				}
			}
			s.handleWebSocket(w, r)
			return
		}

		// Bridge API goes through the full middleware chain (auth, ratelimit, audit, metrics)
		handler.ServeHTTP(w, r)
	})

	addr := fmt.Sprintf("%s:%d", s.bindAddr(), s.port)
	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           rootHandler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:     30 * time.Second,
		IdleTimeout:      120 * time.Second,
		ReadTimeout:      15 * time.Second,
	}

	go s.cleanupStaleQueries()
	go s.cleanupStaleBridgeTokens()

	logger.Infof("Web server started at http://%s:%d", s.bindAddr(), s.port)
	logger.Infof("Registered %d routes", len(router.GetRoutes()))
	logger.Infof("Web security config loaded: cors_origins=%d rate_limit_enabled=%t max_body_bytes=%d",
		len(allowedOrigins), rateLimitEnabled, maxBodyBytes)
	return s.httpServer.ListenAndServe()
}

func allowedOriginsFromConfig(cfg *config.Config) []string {
	if cfg == nil || len(cfg.Web.CORS.AllowedOrigins) == 0 {
		port := 8448
		if cfg != nil && cfg.Web.Port != 0 {
			port = cfg.Web.Port
		}
		return []string{fmt.Sprintf("http://localhost:%d", port), fmt.Sprintf("http://127.0.0.1:%d", port)}
	}
	origins := make([]string, 0, len(cfg.Web.CORS.AllowedOrigins))
	for _, origin := range cfg.Web.CORS.AllowedOrigins {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		origins = append(origins, origin)
	}
	if len(origins) == 0 {
		port := 8448
		if cfg != nil && cfg.Web.Port != 0 {
			port = cfg.Web.Port
		}
		return []string{fmt.Sprintf("http://localhost:%d", port), fmt.Sprintf("http://127.0.0.1:%d", port)}
	}
	return origins
}

// Shutdown 优雅关闭Web服务器
func (s *Server) Shutdown(ctx context.Context) error {
	if s.httpServer == nil {
		return nil
	}

	logger.Info("Shutting down web server...")

	// 取消所有后台goroutine
	if s.shutdownCancel != nil {
		s.shutdownCancel()
	}

	// 停止分布式组件
	if s.distributed != nil && s.distributed.NodeRegistry != nil {
		s.distributed.NodeRegistry.Stop()
	}
	if s.distributed != nil && s.distributed.NodeTaskQueue != nil {
		s.distributed.NodeTaskQueue.Stop()
	}

	// 停止定时任务调度器
	if s.scheduler != nil {
		s.scheduler.Stop()
	}

	if err := s.httpServer.Shutdown(ctx); err != nil {
		return fmt.Errorf("web server shutdown error: %w", err)
	}

	// 停止截图Router（停止健康探测goroutine）
	if s.screenshotRouter != nil {
		s.screenshotRouter.Stop()
	}

	// 关闭Chrome进程
	s.chromeCmdMu.Lock()
	if s.chromeCmd != nil {
		logger.Info("Shutting down Chrome process...")
		if err := s.chromeCmd.Kill(); err != nil {
			logger.Warnf("Failed to kill Chrome process: %v", err)
		} else {
			_, err := s.chromeCmd.Wait()
			if err != nil {
				logger.Warnf("Failed to wait for Chrome process: %v", err)
			}
		}
		s.chromeCmd = nil
	}
	s.chromeCmdMu.Unlock()

	// 关闭所有WebSocket连接
	s.connManager.mutex.Lock()
	for id, managed := range s.connManager.connections {
		if err := managed.conn.Close(); err != nil {
			logger.Warnf("Failed to close WebSocket connection %s: %v", id, err)
		}
	}
	s.connManager.connections = make(map[string]*managedConn)
	s.connManager.mutex.Unlock()

	s.queryWG.Wait()

	logger.Info("Web server shutdown completed")
	return nil
}

// bindAddr returns the configured bind address, defaulting to "127.0.0.1".
func (s *Server) bindAddr() string {
	if s.config != nil && s.config.Web.BindAddress != "" {
		return s.config.Web.BindAddress
	}
	return "127.0.0.1"
}

func (s *Server) cleanupStaleQueries() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.queryMutex.Lock()
			now := time.Now()
			maxAge := 1 * time.Hour
			for id, status := range s.queryStatus {
				if now.Sub(status.StartTime) > maxAge {
					delete(s.queryStatus, id)
				}
			}
			s.queryMutex.Unlock()
		case <-s.shutdownCtx.Done():
			return
		}
	}
}

func (s *Server) cleanupStaleBridgeTokens() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.bridge.mu.Lock()
			now := time.Now().Unix()
			if s.bridge.Tokens != nil {
				for token, exp := range s.bridge.Tokens {
					if exp <= now {
						delete(s.bridge.Tokens, token)
						delete(s.bridge.LastSeen, token)
					}
				}
			}
			if s.bridge.CallbackNonces != nil {
				for key, exp := range s.bridge.CallbackNonces {
					if exp <= now {
						delete(s.bridge.CallbackNonces, key)
					}
				}
			}
			s.bridge.mu.Unlock()
		case <-s.shutdownCtx.Done():
			return
		}
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	health := map[string]interface{}{
		"status": "ok",
		"time":   time.Now().UTC().Format(time.RFC3339),
	}

	_ = json.NewEncoder(w).Encode(health)
}

func parseEnginesParam(r *http.Request) []string {
	_ = r.ParseForm()

	seen := make(map[string]struct{})
	engines := make([]string, 0)
	for _, raw := range r.Form["engines"] {
		for _, part := range strings.Split(raw, ",") {
			engine := strings.TrimSpace(part)
			if engine == "" {
				continue
			}
			if _, ok := seen[engine]; ok {
				continue
			}
			seen[engine] = struct{}{}
			engines = append(engines, engine)
		}
	}

	return engines
}

func parseWSStringList(val interface{}) []string {
	if val == nil {
		return nil
	}

	sanitizeAndAppend := func(out []string, raw string) []string {
		for _, part := range strings.Split(raw, ",") {
			item := strings.TrimSpace(part)
			if item == "" {
				continue
			}
			out = append(out, item)
		}
		return out
	}

	switch v := val.(type) {
	case string:
		return sanitizeAndAppend(nil, v)
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = sanitizeAndAppend(out, item)
		}
		return out
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = sanitizeAndAppend(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func parseWSInt(val interface{}, defaultValue int) int {
	if val == nil {
		return defaultValue
	}

	switch v := val.(type) {
	case float64:
		if v > 0 {
			return int(v)
		}
		return defaultValue
	case int:
		if v > 0 {
			return v
		}
		return defaultValue
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return defaultValue
		}
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
		return defaultValue
	default:
		return defaultValue
	}
}

func validateQueryInput(query string) error {
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("query cannot be empty")
	}
	if len(query) > 1000 {
		return fmt.Errorf("query is too long (maximum 1000 characters)")
	}
	for _, r := range query {
		if r < 32 && r != '\t' && r != '\n' && r != '\r' {
			return fmt.Errorf("Query contains invalid characters")
		}
	}
	return nil
}

func parseBoolValue(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseWSBool(raw interface{}) bool {
	switch value := raw.(type) {
	case bool:
		return value
	case string:
		return parseBoolValue(value)
	case float64:
		return value != 0
	case int:
		return value != 0
	default:
		return false
	}
}

func appendUniqueStrings(base []string, extra []string) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	merged := make([]string, 0, len(base)+len(extra))
	for _, item := range base {
		if strings.TrimSpace(item) == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		merged = append(merged, item)
	}
	for _, item := range extra {
		if strings.TrimSpace(item) == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		merged = append(merged, item)
	}
	return merged
}

// maskAPIKey 屏蔽API密钥，用于日志输出
func maskAPIKey(apiKey string) string {
	if len(apiKey) <= 8 {
		return "****"
	}
	return apiKey[:4] + "****" + apiKey[len(apiKey)-4:]
}

// GetVersion 获取服务器版本
func (s *Server) GetVersion() string {
	return "2.0.0"
}

// GetUptime 获取服务器运行时间
func (s *Server) GetUptime() time.Duration {
	return time.Since(s.startTime)
}
