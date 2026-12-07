package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
	"github.com/ElaineRosa6/unimap-v2/internal/mcpserver"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// Server HTTP 服务器（纯 API 服务，无 Web UI）
type Server struct {
	port              int
	serverMu          sync.Mutex
	closed            bool
	httpServer        *http.Server
	config            *config.Config
	v2QueryService    *service.V2QueryService
	apiAuth           *auth.AuthMiddleware
	apiKeyManager     *auth.APIKeyManager
	skillAPI          *skill.SkillAPIServer
	mcpHandler        http.Handler
	pdTools           *pdtools.Manager
	icpClient         *icp.Client
	fengniaoClient    *fengniao.Client
	reachProber       *reachability.Prober
	engineRegistry    *engine.EngineRegistry
	credentialManager *credentials.Manager
	shutdownCtx       context.Context
	shutdownCancel    context.CancelFunc
	startTime         time.Time
}

// NewServer 创建 HTTP 服务器
func NewServer(port int, cfg *config.Config) (*Server, error) {
	apiKeyStore := cfg.Web.Auth.APIKeyStore
	if apiKeyStore == "" {
		apiKeyStore = config.DefaultAPIKeyStorePath
	}
	assembly, err := skillruntime.Assemble(cfg)
	if err != nil {
		return nil, err
	}
	engineRegistry := assembly.EngineRegistry
	v2QueryService := assembly.QueryService
	icpClient := assembly.ICPClient
	pdTools := assembly.PDTools
	fengniaoClient := assembly.FengniaoClient
	reachProber := assembly.ReachProber
	credentialManager := assembly.CredentialManager
	skillRegistry := assembly.SkillRegistry

	// 与 ICP 同理：没配置就不注册这个工具，工具列表里不该出现必然报错的假选项。
	skillAPI := skill.NewSkillAPIServer(skillRegistry)
	skillAPI.RegisterRoutes()
	// MCP 走无状态传输 + 可选快照落盘：persistence 关掉时不给目录，
	// 此时 persist=true 会显式报错，而不是悄悄写到谁也找不到的地方。
	mcpOpts := mcpserver.Options{
		PersistenceDir: persistenceDir(cfg),
	}
	if cfg != nil {
		mcpOpts.AsyncTimeout = time.Duration(cfg.MCP.AsyncTimeoutSeconds) * time.Second
		mcpOpts.TaskTTL = time.Duration(cfg.MCP.TaskTTLSeconds) * time.Second
		mcpOpts.MaxTasks = cfg.MCP.MaxTasks
	}
	mcpHandler := mcpserver.NewHandlerWithOptions(skillRegistry, mcpOpts)

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	apiKeyManager := auth.NewAPIKeyManager(apiKeyStore)
	srv := &Server{
		port:              port,
		config:            cfg,
		v2QueryService:    v2QueryService,
		skillAPI:          skillAPI,
		mcpHandler:        mcpHandler,
		pdTools:           pdTools,
		icpClient:         icpClient,
		fengniaoClient:    fengniaoClient,
		reachProber:       reachProber,
		engineRegistry:    engineRegistry,
		credentialManager: credentialManager,
		apiAuth:           auth.NewAuthMiddleware(apiKeyManager),
		apiKeyManager:     apiKeyManager,
		shutdownCtx:       shutdownCtx,
		shutdownCancel:    shutdownCancel,
		startTime:         time.Now(),
	}

	return srv, nil
}

func corsMiddleware(allowedOrigins, allowedMethods, allowedHeaders, exposedHeaders []string, allowCredentials bool, maxAge int) func(http.Handler) http.Handler {
	originsMap := make(map[string]bool)
	for _, o := range allowedOrigins {
		originsMap[o] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")

			// 通配和凭据不能同时声明：浏览器会拒绝 "Access-Control-Allow-Origin: *"
			// 配合 credentials，写出去反而是无效配置。只有在命中具体 Origin
			// 时才发 Allow-Credentials。
			allowedOrigin := false
			if originsMap["*"] {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else if originsMap[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				allowedOrigin = origin != ""
			}

			if allowCredentials && allowedOrigin {
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}

			w.Header().Set("Access-Control-Allow-Methods", strings.Join(allowedMethods, ", "))
			w.Header().Set("Access-Control-Allow-Headers", strings.Join(allowedHeaders, ", "))
			if len(exposedHeaders) > 0 {
				w.Header().Set("Access-Control-Expose-Headers", strings.Join(exposedHeaders, ", "))
			}
			if maxAge > 0 {
				w.Header().Set("Access-Control-Max-Age", fmt.Sprintf("%d", maxAge))
			}

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func rateLimitMiddleware(requestsPerWindow int, windowSeconds int) func(http.Handler) http.Handler {
	if requestsPerWindow <= 0 {
		requestsPerWindow = 60
	}
	if windowSeconds <= 0 {
		windowSeconds = 60
	}
	const maxRateLimitClients = 10000

	type clientInfo struct {
		count       int
		windowStart time.Time
	}
	clients := make(map[string]*clientInfo)
	var mu sync.Mutex
	var requestCount uint64

	cleanup := func(now time.Time) {
		for ip, info := range clients {
			if now.Sub(info.windowStart) >= time.Duration(windowSeconds)*time.Second {
				delete(clients, ip)
			}
		}
	}

	evictOldest := func() {
		var oldestIP string
		var oldestTime time.Time
		first := true
		for ip, info := range clients {
			if first || info.windowStart.Before(oldestTime) {
				oldestIP = ip
				oldestTime = info.windowStart
				first = false
			}
		}
		if oldestIP != "" {
			delete(clients, oldestIP)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 只按真实对端地址限流，且去掉端口：X-Forwarded-For 是客户端可
			// 伪造的头，信它等于给每个请求都发一张新身份证。前面有反向代理时
			// 由代理层自己限流。
			ip := r.RemoteAddr
			if host, _, err := net.SplitHostPort(ip); err == nil {
				ip = host
			}

			mu.Lock()
			now := time.Now()
			requestCount++
			if requestCount%256 == 0 {
				cleanup(now)
			}
			info, exists := clients[ip]

			if !exists || now.Sub(info.windowStart) >= time.Duration(windowSeconds)*time.Second {
				if !exists && len(clients) >= maxRateLimitClients {
					cleanup(now)
					if len(clients) >= maxRateLimitClients {
						evictOldest()
					}
				}
				clients[ip] = &clientInfo{count: 1, windowStart: now}
				mu.Unlock()
				next.ServeHTTP(w, r)
				return
			}

			info.count++
			if info.count > requestsPerWindow {
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", fmt.Sprintf("%d", windowSeconds))
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"code":    "rate_limited",
					"message": "too many requests",
					"status":  "error",
				})
				return
			}
			mu.Unlock()

			next.ServeHTTP(w, r)
		})
	}
}

// maxBodyMiddleware 把请求体限制在配置的上限内。配置项一直存在却没落地，
// 等于任何人可以往 JSON 解码器里灌任意大的体。
func maxBodyMiddleware(limit int64) func(http.Handler) http.Handler {
	if limit <= 0 {
		limit = 10 * 1024 * 1024
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// serverTimeouts 从配置读出 HTTP 服务器的三个超时（web.server.*，单位秒）。
//
// WriteTimeout 默认 300 秒，与 aggressive 模式的默认整轮预算对齐：查询在写出
// 第一个字节之前要跑完端口验证、标注与 PDTools，写超时小于这个预算会把合法
// 请求截断。零值与缺失配置都回落同一套内置默认，负数在配置加载时已被拒绝。
func serverTimeouts(cfg *config.Config) (readHeader, write, idle time.Duration) {
	readHeader, write, idle = 10*time.Second, 300*time.Second, 120*time.Second
	if cfg == nil {
		return readHeader, write, idle
	}
	if cfg.Web.Server.ReadHeaderTimeout > 0 {
		readHeader = time.Duration(cfg.Web.Server.ReadHeaderTimeout) * time.Second
	}
	if cfg.Web.Server.WriteTimeout > 0 {
		write = time.Duration(cfg.Web.Server.WriteTimeout) * time.Second
	}
	if cfg.Web.Server.IdleTimeout > 0 {
		idle = time.Duration(cfg.Web.Server.IdleTimeout) * time.Second
	}
	return readHeader, write, idle
}

// Start 启动 HTTP 服务器
func (s *Server) Start() error {
	router := NewRouter(s)
	mux := router.RegisterRoutes()

	handler := requestIDMiddleware(mux)

	maxBodyBytes := int64(0)
	if s.config != nil {
		maxBodyBytes = s.config.Web.RequestLimits.MaxBodyBytes
	}
	handler = maxBodyMiddleware(maxBodyBytes)(handler)

	if s.config != nil && s.config.Web.RateLimit.Enabled {
		handler = rateLimitMiddleware(
			s.config.Web.RateLimit.RequestsPerWindow,
			s.config.Web.RateLimit.WindowSeconds,
		)(handler)
	}

	if s.config != nil && len(s.config.Web.CORS.AllowedOrigins) > 0 {
		handler = corsMiddleware(
			s.config.Web.CORS.AllowedOrigins,
			s.config.Web.CORS.AllowedMethods,
			s.config.Web.CORS.AllowedHeaders,
			s.config.Web.CORS.ExposedHeaders,
			s.config.Web.CORS.AllowCredentials,
			s.config.Web.CORS.MaxAge,
		)(handler)
	}

	bindAddress := "127.0.0.1"
	if s.config != nil && strings.TrimSpace(s.config.Web.BindAddress) != "" {
		bindAddress = strings.TrimSpace(s.config.Web.BindAddress)
	}
	addr := net.JoinHostPort(bindAddress, strconv.Itoa(s.port))
	readHeaderTimeout, writeTimeout, idleTimeout := serverTimeouts(s.config)
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	s.serverMu.Lock()
	if s.closed {
		s.serverMu.Unlock()
		return http.ErrServerClosed
	}
	s.httpServer = srv
	s.serverMu.Unlock()

	logger.Infof("HTTP server started at %s", addr)
	return srv.ListenAndServe()
}

// Shutdown 优雅关闭
func (s *Server) Shutdown(ctx context.Context) error {
	if s.shutdownCancel != nil {
		s.shutdownCancel()
	}
	s.serverMu.Lock()
	s.closed = true
	srv := s.httpServer
	s.serverMu.Unlock()

	var shutdownErr error
	if srv != nil {
		shutdownErr = srv.Shutdown(ctx)
	}
	if s.apiKeyManager != nil {
		s.apiKeyManager.Stop()
	}
	if s.credentialManager != nil {
		s.credentialManager.Close()
	}
	return shutdownErr
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// 检查引擎连接状态
	engineStatus := make(map[string]bool)
	if s.v2QueryService != nil {
		engines := s.v2QueryService.GetAvailableEngines()
		for _, engineName := range engines {
			engineStatus[engineName] = true
		}
	}

	// 可选组件只做本地自检：ICP 看配置是否完整，PDTools 看二进制是否在 PATH。
	// 两者都不发远端请求，因此这里不会消耗任何查询额度。
	components := skillruntime.Components(s.icpClient, s.fengniaoClient, s.pdTools)

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		// status 只反映服务本身是否存活：可选组件没启用或缺依赖不改变它，
		// 否则容器编排会把一个纯配置问题当成进程故障。组件实况在 components 里。
		"status":     "ok",
		"time":       time.Now().UTC().Format(time.RFC3339),
		"version":    s.GetVersion(),
		"build":      appversion.Current(),
		"uptime":     s.GetUptime().Seconds(),
		"engines":    engineStatus,
		"icp":        components["icp"].Usable(),
		"pdtools":    components["pdtools"].Usable(),
		"components": components,
	})
}

// GetVersion 获取服务器版本
func (s *Server) GetVersion() string {
	return appversion.Short()
}

// GetUptime 获取服务器运行时间
func (s *Server) GetUptime() time.Duration {
	return time.Since(s.startTime)
}

// persistenceDir 返回快照落盘目录；persistence 关掉时返回空串，让"要落盘但
// 没有目录"变成一个显式错误，而不是默认写到临时目录里。
func persistenceDir(cfg *config.Config) string {
	if cfg == nil || !cfg.Persistence.Enabled {
		return ""
	}
	return cfg.Persistence.Directory
}
