package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// Server HTTP 服务器（纯 API 服务，无 Web UI）
type Server struct {
	port              int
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
	engineRegistry := skillruntime.BuildEngineRegistry(cfg)

	// 创建 V2 查询服务
	v2QueryService := service.NewV2QueryService(engineRegistry)
	if cfg.Persistence.Enabled {
		v2QueryService.SetResultStore(service.NewFileResultStore(cfg.Persistence.Directory, cfg.Persistence.RetentionDays, cfg.Persistence.MaxRecords))
	}

	// 初始化 ICP 查询客户端
	icpClient := icp.NewClient(icp.Config{
		Enabled:       cfg.ICP.Enabled,
		BaseURL:       cfg.ICP.BaseURL,
		APIKey:        cfg.ICP.APIKey,
		Timeout:       cfg.ICP.Timeout,
		DefaultType:   cfg.ICP.DefaultType,
		MaxConcurrent: cfg.ICP.MaxConcurrent,
		MinIntervalMS: cfg.ICP.MinIntervalMS,
	})

	pdTools := buildPDToolsManager(cfg)
	fengniaoClient := skillruntime.BuildFengniaoClient(cfg)
	v2QueryService.SetPDTools(pdTools)

	proxyURL := skillruntime.ConfiguredProxyURL(cfg)
	if proxyURL != "" {
		pdTools.SetProxy(proxyURL)
	}
	credentialManager, err := credentials.NewManager(
		credentials.NewStore(cfg.Web.Auth.CredentialStore, cfg.Web.Auth.CredentialKeyFile),
		engineRegistry,
		credentials.Config{
			ProxyURL: proxyURL,
			BaseURLs: skillruntime.ConfiguredBaseURLs(cfg),
			// 配置文件里的凭据是池子的基础槽位；加密存储里只放运行期改过的
			// 槽位，按 id 覆盖到这些槽位上。
			BaseRecords: skillruntime.ConfiguredCredentialRecords(cfg),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("initialize credential manager: %w", err)
	}

	// 初始化 Skill API Server
	skillRegistry := skillruntime.BuildSkillRegistry(v2QueryService, engineRegistry, icpClient, fengniaoClient, skillruntime.BuildBrowserCapturer(cfg))
	// 与 ICP 同理：没配置就不注册这个工具，工具列表里不该出现必然报错的假选项。
	skillAPI := skill.NewSkillAPIServer(skillRegistry)
	skillAPI.RegisterRoutes()
	mcpHandler := mcpserver.NewHandler(skillRegistry)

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

	bindAddress := "127.0.0.1"
	if s.config != nil && strings.TrimSpace(s.config.Web.BindAddress) != "" {
		bindAddress = strings.TrimSpace(s.config.Web.BindAddress)
	}
	addr := fmt.Sprintf("%s:%d", bindAddress, s.port)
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

	json.NewEncoder(w).Encode(map[string]interface{}{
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

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// GetVersion 获取服务器版本
func (s *Server) GetVersion() string {
	return appversion.Short()
}

// GetUptime 获取服务器运行时间
func (s *Server) GetUptime() time.Duration {
	return time.Since(s.startTime)
}
