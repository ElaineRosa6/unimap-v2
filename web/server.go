package web

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"html/template"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// Server Web服务器
type Server struct {
	port           int
	httpServer     *http.Server
	templates      *template.Template
	config         *config.Config
	configManager  *config.Manager
	v2QueryService *service.V2QueryService
	apiAuth        *auth.AuthMiddleware
	mcpServer      *skill.MCPServer
	pdTools        *pdtools.Manager
	icpClient      *icp.Client
	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	startTime      time.Time
}

// NewServer 创建Web服务器
func NewServer(port int, cfg *config.Config, cfgManager *config.Manager) (*Server, error) {
	webRoot, err := resolveWebRoot()
	if err != nil {
		return nil, err
	}

	funcMap := template.FuncMap{
		"mul": func(a, b float64) float64 { return a * b },
		"div": func(a, b float64) float64 {
			if b == 0 { return 0 }
			return a / b
		},
		"float": func(a int) float64 { return float64(a) },
		"join":  func(elems []string, sep string) string { return strings.Join(elems, sep) },
		"dict": func(values ...interface{}) map[string]interface{} {
			d := make(map[string]interface{})
			for i := 0; i < len(values)-1; i += 2 {
				key, ok := values[i].(string)
				if ok {
					d[key] = values[i+1]
				}
			}
			return d
		},
	}

	tmpl := template.New("").Funcs(funcMap)
	templates, err := tmpl.ParseGlob(filepath.Join(webRoot, "templates", "*.html"))
	if err != nil {
		return nil, fmt.Errorf("failed to parse templates: %w", err)
	}

	// 初始化引擎注册表
	engineRegistry := engine.NewEngineRegistry()
	if cfg.Engines.Fofa.Enabled {
		engineRegistry.Register("fofa", engine.NewFofaAdapter(cfg.Engines.Fofa.APIKey, cfg.Engines.Fofa.Email))
	}
	if cfg.Engines.Hunter.Enabled {
		engineRegistry.Register("hunter", engine.NewHunterAdapter(cfg.Engines.Hunter.APIKey))
	}
	if cfg.Engines.Quake.Enabled {
		engineRegistry.Register("quake", engine.NewQuakeAdapter(cfg.Engines.Quake.APIKey))
	}
	if cfg.Engines.Zoomeye.Enabled {
		engineRegistry.Register("zoomeye", engine.NewZoomEyeAdapter(cfg.Engines.Zoomeye.APIKey))
	}
	if cfg.Engines.Shodan.Enabled {
		engineRegistry.Register("shodan", engine.NewShodanAdapter(cfg.Engines.Shodan.APIKey))
	}

	// 创建 V2 查询服务
	v2QueryService := service.NewV2QueryService(engineRegistry)

	// 初始化 ICP 查询客户端
	icpClient := icp.NewClient(icp.Config{
		Enabled: cfg.ICP.Enabled,
		APIURL:  cfg.ICP.APIURL,
		APIKey:  cfg.ICP.APIKey,
		Timeout: cfg.ICP.Timeout,
	})

	// 初始化 ProjectDiscovery 工具管理器
	pdToolsConfig := pdtools.ToolsConfig{
		Subfinder: pdtools.ToolConfig{
			Enabled:    cfg.PDTools.Subfinder.Enabled,
			BinaryPath: cfg.PDTools.Subfinder.BinaryPath,
			ExtraArgs:  cfg.PDTools.Subfinder.ExtraArgs,
			Timeout:    cfg.PDTools.Subfinder.Timeout,
		},
		Naabu: pdtools.ToolConfig{
			Enabled:    cfg.PDTools.Naabu.Enabled,
			BinaryPath: cfg.PDTools.Naabu.BinaryPath,
			ExtraArgs:  cfg.PDTools.Naabu.ExtraArgs,
			Timeout:    cfg.PDTools.Naabu.Timeout,
		},
		Httpx: pdtools.ToolConfig{
			Enabled:    cfg.PDTools.Httpx.Enabled,
			BinaryPath: cfg.PDTools.Httpx.BinaryPath,
			ExtraArgs:  cfg.PDTools.Httpx.ExtraArgs,
			Timeout:    cfg.PDTools.Httpx.Timeout,
		},
		Nuclei: pdtools.ToolConfig{
			Enabled:    cfg.PDTools.Nuclei.Enabled,
			BinaryPath: cfg.PDTools.Nuclei.BinaryPath,
			ExtraArgs:  cfg.PDTools.Nuclei.ExtraArgs,
			Timeout:    cfg.PDTools.Nuclei.Timeout,
		},
	}
	pdTools := pdtools.NewManager(pdToolsConfig)

	// 设置代理
	if cfg.Proxy.Enabled {
		proxyURL := cfg.Proxy.HTTP
		if proxyURL == "" {
			proxyURL = cfg.Proxy.SOCKS5
		}
		pdTools.SetProxy(proxyURL)
	}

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

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	srv := &Server{
		port:           port,
		templates:      templates,
		config:         cfg,
		configManager:  cfgManager,
		v2QueryService: v2QueryService,
		mcpServer:      mcpServer,
		pdTools:        pdTools,
		icpClient:      icpClient,
		apiAuth:        auth.NewAuthMiddleware(auth.NewAPIKeyManager("./data/api_keys.json")),
		shutdownCtx:    shutdownCtx,
		shutdownCancel: shutdownCancel,
		startTime:      time.Now(),
	}

	return srv, nil
}

func resolveWebRoot() (string, error) {
	if env := strings.TrimSpace(os.Getenv("UNIMAP_WEB_ROOT")); env != "" {
		if isWebRoot(env) {
			return env, nil
		}
		return "", fmt.Errorf("UNIMAP_WEB_ROOT=%s is not valid", env)
	}

	candidates := []string{".", "./web"}
	for _, c := range candidates {
		if isWebRoot(c) {
			return c, nil
		}
	}

	return ".", nil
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

func generateCSPNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

type contextKey string

const cspNonceKey contextKey = "csp_nonce"

func securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := generateCSPNonce()
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy",
			fmt.Sprintf("default-src 'self'; script-src 'self' 'nonce-%s'; style-src 'self' 'unsafe-inline'", nonce))
		ctx := context.WithValue(r.Context(), cspNonceKey, nonce)
		next.ServeHTTP(w, r.WithContext(ctx))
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
		count    int
		windowStart time.Time
	}
	clients := make(map[string]*clientInfo)
	var mu sync.Mutex

	go func() {
		ticker := time.NewTicker(time.Duration(windowSeconds) * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			mu.Lock()
			now := time.Now()
			for ip, info := range clients {
				if now.Sub(info.windowStart) >= time.Duration(windowSeconds)*time.Second {
					delete(clients, ip)
				}
			}
			mu.Unlock()
		}
	}()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := r.RemoteAddr
			if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
				ip = strings.Split(forwarded, ",")[0]
			}

			mu.Lock()
			info, exists := clients[ip]
			now := time.Now()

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

// Start 启动Web服务器
func (s *Server) Start() error {
	router := NewRouter(s)
	mux := router.RegisterRoutes()

	handler := securityMiddleware(mux)
	handler = requestIDMiddleware(handler)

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

	logger.Infof("Web server started at %s", addr)
	return s.httpServer.ListenAndServe()
}

// Shutdown 优雅关闭
func (s *Server) Shutdown(ctx context.Context) error {
	if s.httpServer == nil {
		return nil
	}
	if s.shutdownCancel != nil {
		s.shutdownCancel()
	}
	return s.httpServer.Shutdown(ctx)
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
		"status":     "ok",
		"time":       time.Now().UTC().Format(time.RFC3339),
		"version":    s.GetVersion(),
		"uptime":     s.GetUptime().Seconds(),
		"engines":    engineStatus,
		"icp":        icpStatus,
		"pdtools":    pdToolsStatus,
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
