package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// Server HTTP 服务器（纯 API 服务，无 Web UI）
type Server struct {
	port              int
	httpServer        *http.Server
	config            *config.Config
	configManager     *config.Manager
	v2QueryService    *service.V2QueryService
	apiAuth           *auth.AuthMiddleware
	apiKeyManager     *auth.APIKeyManager
	skillAPI          *skill.SkillAPIServer
	pdTools           *pdtools.Manager
	icpClient         *icp.Client
	engineRegistry    *engine.EngineRegistry
	credentialManager *credentials.Manager
	executor          *executor.Executor
	processor         *processor.ResultProcessor
	shutdownCtx       context.Context
	shutdownCancel    context.CancelFunc
	startTime         time.Time
}

// NewServer 创建 HTTP 服务器
func NewServer(port int, cfg *config.Config, cfgManager *config.Manager) (*Server, error) {
	apiKeyStore := cfg.Web.Auth.APIKeyStore
	if apiKeyStore == "" {
		apiKeyStore = config.DefaultAPIKeyStorePath
	}
	engineRegistry := buildEngineRegistry(cfg)

	// 创建 V2 查询服务
	v2QueryService := service.NewV2QueryService(engineRegistry)
	if cfg.Persistence.Enabled {
		v2QueryService.SetResultStore(service.NewFileResultStore(cfg.Persistence.Directory, cfg.Persistence.RetentionDays, cfg.Persistence.MaxRecords))
	}

	// 初始化 ICP 查询客户端
	icpClient := icp.NewClient(icp.Config{
		Enabled: cfg.ICP.Enabled,
		APIURL:  cfg.ICP.APIURL,
		APIKey:  cfg.ICP.APIKey,
		Timeout: cfg.ICP.Timeout,
	})

	pdTools := buildPDToolsManager(cfg)
	resultProcessor := processor.NewResultProcessor()
	queryExecutor := executor.NewExecutor(engineRegistry, resultProcessor)
	queryExecutor.SetPDTools(pdTools)

	proxyURL := configuredProxyURL(cfg)
	if proxyURL != "" {
		pdTools.SetProxy(proxyURL)
		engineRegistry.SetProxyAll(proxyURL)
	}
	credentialManager, err := credentials.NewManager(
		credentials.NewStore(cfg.Web.Auth.CredentialStore, cfg.Web.Auth.CredentialKeyFile),
		engineRegistry,
		proxyURL,
		map[string]string{"fofa": cfg.Engines.Fofa.BaseURL},
	)
	if err != nil {
		return nil, fmt.Errorf("initialize credential manager: %w", err)
	}

	// 初始化 Skill API Server
	skillRegistry := skill.NewSkillRegistry()
	querySvcAdapter := &queryServiceAdapter{svc: v2QueryService}
	quotaMgrAdapter := &quotaManagerAdapter{registry: engineRegistry}
	engineRegAdapter := &engineRegistryAdapter{registry: engineRegistry}
	skillRegistry.Register(skill.NewQuerySkill(querySvcAdapter, quotaMgrAdapter))
	skillRegistry.Register(skill.NewQuotaSkill(quotaMgrAdapter, engineRegAdapter))
	skillRegistry.Register(skill.NewEngineSkill(engineRegAdapter))
	skillAPI := skill.NewSkillAPIServer(skillRegistry)
	skillAPI.RegisterRoutes()

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	apiKeyManager := auth.NewAPIKeyManager(apiKeyStore)
	srv := &Server{
		port:              port,
		config:            cfg,
		configManager:     cfgManager,
		v2QueryService:    v2QueryService,
		skillAPI:          skillAPI,
		pdTools:           pdTools,
		icpClient:         icpClient,
		engineRegistry:    engineRegistry,
		credentialManager: credentialManager,
		executor:          queryExecutor,
		processor:         resultProcessor,
		apiAuth:           auth.NewAuthMiddleware(apiKeyManager),
		apiKeyManager:     apiKeyManager,
		shutdownCtx:       shutdownCtx,
		shutdownCancel:    shutdownCancel,
		startTime:         time.Now(),
	}

	return srv, nil
}

func buildEngineRegistry(cfg *config.Config) *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	if cfg.Engines.Fofa.Enabled {
		if len(cfg.Engines.Fofa.Cookies) > 0 && cfg.Engines.Fofa.APIKey == "" {
			registry.Register("fofa", engine.NewFofaAdapterWithCookie(toEngineCookies(cfg.Engines.Fofa.Cookies)))
		} else {
			registry.Register("fofa", engine.NewFofaAdapterWithBaseURL(cfg.Engines.Fofa.APIKey, cfg.Engines.Fofa.Email, cfg.Engines.Fofa.BaseURL))
		}
	}
	if cfg.Engines.Hunter.Enabled {
		if len(cfg.Engines.Hunter.Cookies) > 0 && cfg.Engines.Hunter.APIKey == "" {
			registry.Register("hunter", engine.NewHunterAdapterWithCookie(toEngineCookies(cfg.Engines.Hunter.Cookies)))
		} else {
			registry.Register("hunter", engine.NewHunterAdapter(cfg.Engines.Hunter.APIKey))
		}
	}
	if cfg.Engines.Quake.Enabled {
		if len(cfg.Engines.Quake.Cookies) > 0 && cfg.Engines.Quake.APIKey == "" {
			registry.Register("quake", engine.NewQuakeAdapterWithCookie(toEngineCookies(cfg.Engines.Quake.Cookies)))
		} else {
			registry.Register("quake", engine.NewQuakeAdapter(cfg.Engines.Quake.APIKey))
		}
	}
	if cfg.Engines.Zoomeye.Enabled {
		if len(cfg.Engines.Zoomeye.Cookies) > 0 && cfg.Engines.Zoomeye.APIKey == "" {
			registry.Register("zoomeye", engine.NewZoomEyeAdapterWithCookie(toEngineCookies(cfg.Engines.Zoomeye.Cookies)))
		} else {
			registry.Register("zoomeye", engine.NewZoomEyeAdapter(cfg.Engines.Zoomeye.APIKey))
		}
	}
	if cfg.Engines.Shodan.Enabled {
		registry.Register("shodan", engine.NewShodanAdapter(cfg.Engines.Shodan.APIKey))
	}
	return registry
}

func buildPDToolsManager(cfg *config.Config) *pdtools.Manager {
	tool := func(enabled bool, binaryPath string, extraArgs []string, timeout int) pdtools.ToolConfig {
		return pdtools.ToolConfig{Enabled: enabled, BinaryPath: binaryPath, ExtraArgs: extraArgs, Timeout: timeout}
	}
	return pdtools.NewManager(pdtools.ToolsConfig{
		Subfinder: tool(cfg.PDTools.Subfinder.Enabled, cfg.PDTools.Subfinder.BinaryPath, cfg.PDTools.Subfinder.ExtraArgs, cfg.PDTools.Subfinder.Timeout),
		Naabu:     tool(cfg.PDTools.Naabu.Enabled, cfg.PDTools.Naabu.BinaryPath, cfg.PDTools.Naabu.ExtraArgs, cfg.PDTools.Naabu.Timeout),
		Httpx:     tool(cfg.PDTools.Httpx.Enabled, cfg.PDTools.Httpx.BinaryPath, cfg.PDTools.Httpx.ExtraArgs, cfg.PDTools.Httpx.Timeout),
		Nuclei:    tool(cfg.PDTools.Nuclei.Enabled, cfg.PDTools.Nuclei.BinaryPath, cfg.PDTools.Nuclei.ExtraArgs, cfg.PDTools.Nuclei.Timeout),
	})
}

func configuredProxyURL(cfg *config.Config) string {
	if !cfg.Proxy.Enabled {
		return ""
	}
	if cfg.Proxy.HTTP != "" {
		return cfg.Proxy.HTTP
	}
	return cfg.Proxy.SOCKS5
}

func corsMiddleware(allowedOrigins []string, allowedMethods []string, allowedHeaders []string, allowCredentials bool, maxAge int) func(http.Handler) http.Handler {
	originsMap := make(map[string]bool)
	for _, o := range allowedOrigins {
		originsMap[o] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")

			if originsMap["*"] {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else if originsMap[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
			}

			if allowCredentials {
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}

			w.Header().Set("Access-Control-Allow-Methods", strings.Join(allowedMethods, ", "))
			w.Header().Set("Access-Control-Allow-Headers", strings.Join(allowedHeaders, ", "))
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

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := r.RemoteAddr
			if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
				ip = strings.Split(forwarded, ",")[0]
			}

			mu.Lock()
			now := time.Now()
			requestCount++
			if requestCount%256 == 0 {
				cleanup(now)
			}
			info, exists := clients[ip]

			if !exists || now.Sub(info.windowStart) >= time.Duration(windowSeconds)*time.Second {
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
				json.NewEncoder(w).Encode(map[string]interface{}{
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

// Start 启动 HTTP 服务器
func (s *Server) Start() error {
	router := NewRouter(s)
	mux := router.RegisterRoutes()

	handler := requestIDMiddleware(mux)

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
			s.config.Web.CORS.AllowCredentials,
			s.config.Web.CORS.MaxAge,
		)(handler)
	}

	if s.config != nil && s.config.Web.Auth.Enabled {
		handler = s.adminAuthMiddleware()(handler)
	}

	addr := fmt.Sprintf("127.0.0.1:%d", s.port)
	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	logger.Infof("HTTP server started at %s", addr)
	return s.httpServer.ListenAndServe()
}

// Shutdown 优雅关闭
func (s *Server) Shutdown(ctx context.Context) error {
	if s.credentialManager != nil {
		s.credentialManager.Close()
	}
	if s.apiKeyManager != nil {
		s.apiKeyManager.Stop()
	}
	if s.httpServer == nil {
		return nil
	}
	if s.shutdownCancel != nil {
		s.shutdownCancel()
	}
	return s.httpServer.Shutdown(ctx)
}

func toEngineCookies(cookies []config.Cookie) []engine.CookieConfig {
	result := make([]engine.CookieConfig, len(cookies))
	for i, cookie := range cookies {
		result[i] = engine.CookieConfig{Name: cookie.Name, Value: cookie.Value, Domain: cookie.Domain, Path: cookie.Path, HTTPOnly: cookie.HTTPOnly, Secure: cookie.Secure}
	}
	return result
}

func (s *Server) adminAuthMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s.config == nil || !s.config.Web.Auth.Enabled {
				next.ServeHTTP(w, r)
				return
			}

			adminToken := s.config.Web.Auth.AdminToken
			if adminToken == "" {
				next.ServeHTTP(w, r)
				return
			}

			token := r.Header.Get("X-Admin-Token")
			if token == "" {
				token = r.URL.Query().Get("token")
			}

			if token != adminToken {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"code":    "unauthorized",
					"message": "admin token is required",
					"status":  "error",
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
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

	// 检查 ICP 客户端状态
	icpStatus := s.icpClient != nil

	// 检查 PD 工具状态
	pdToolsStatus := s.pdTools != nil

	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":  "ok",
		"time":    time.Now().UTC().Format(time.RFC3339),
		"version": s.GetVersion(),
		"uptime":  s.GetUptime().Seconds(),
		"engines": engineStatus,
		"icp":     icpStatus,
		"pdtools": pdToolsStatus,
	})
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// GetVersion 获取服务器版本
func (s *Server) GetVersion() string {
	return "2.0.0"
}

// GetUptime 获取服务器运行时间
func (s *Server) GetUptime() time.Duration {
	return time.Since(s.startTime)
}
