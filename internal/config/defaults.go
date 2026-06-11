package config

import (
	"fmt"
	"strings"
)

// applyDefaults 应用默认值
func (m *Manager) applyDefaults(config *Config) {
	// 默认引擎配置
	if config.Engines.Quake.BaseURL == "" {
		config.Engines.Quake.BaseURL = "https://quake.360.net/api"
	}
	if config.Engines.Quake.QPS == 0 {
		config.Engines.Quake.QPS = 5
	}
	if config.Engines.Quake.Timeout == 0 {
		config.Engines.Quake.Timeout = 30
	}

	if config.Engines.Zoomeye.BaseURL == "" {
		config.Engines.Zoomeye.BaseURL = "https://api.zoomeye.org"
	}
	if config.Engines.Zoomeye.QPS == 0 {
		config.Engines.Zoomeye.QPS = 3
	}
	if config.Engines.Zoomeye.Timeout == 0 {
		config.Engines.Zoomeye.Timeout = 30
	}

	if config.Engines.Hunter.BaseURL == "" {
		config.Engines.Hunter.BaseURL = "https://hunter.qianxin.com"
	}
	if config.Engines.Hunter.QPS == 0 {
		config.Engines.Hunter.QPS = 5
	}
	if config.Engines.Hunter.Timeout == 0 {
		config.Engines.Hunter.Timeout = 30
	}

	if config.Engines.Fofa.BaseURL == "" {
		config.Engines.Fofa.BaseURL = "https://fofa.info"
	}
	if config.Engines.Fofa.WebURL == "" {
		config.Engines.Fofa.WebURL = "https://fofa.info"
	}
	if config.Engines.Fofa.QPS == 0 {
		config.Engines.Fofa.QPS = 3
	}
	if config.Engines.Fofa.Timeout == 0 {
		config.Engines.Fofa.Timeout = 30
	}

	if config.Engines.Shodan.BaseURL == "" {
		config.Engines.Shodan.BaseURL = "https://api.shodan.io"
	}
	if config.Engines.Shodan.QPS == 0 {
		config.Engines.Shodan.QPS = 1
	}
	if config.Engines.Shodan.Timeout == 0 {
		config.Engines.Shodan.Timeout = 30
	}

	// 默认系统配置
	if config.System.MaxConcurrent == 0 {
		config.System.MaxConcurrent = 10
	}
	if config.System.CacheTTL == 0 {
		config.System.CacheTTL = 3600
	}
	if config.System.CacheMaxSize == 0 {
		config.System.CacheMaxSize = 1000
	}
	if config.System.CacheCleanupInterval == 0 {
		config.System.CacheCleanupInterval = 300
	}
	if config.System.RetryAttempts == 0 {
		config.System.RetryAttempts = 3
	}
	if config.System.UserAgent == "" {
		config.System.UserAgent = "UniMap-ICP-Hunter/1.0"
	}

	// 默认日志配置
	if config.Log.Level == "" {
		config.Log.Level = "info"
	}
	if config.Log.Encoding == "" {
		config.Log.Encoding = "console"
	}

	// 默认截图配置
	if config.Screenshot.Headless == nil {
		defaultHeadless := true
		config.Screenshot.Headless = &defaultHeadless
	}
	// Log.File 默认为空，表示只输出到标准输出

	// 默认截图配置
	if config.Screenshot.BaseDir == "" {
		config.Screenshot.BaseDir = "./screenshots"
	}
	if strings.TrimSpace(config.Screenshot.Engine) == "" {
		config.Screenshot.Engine = "cdp"
	}

	// 解析截图模式：新字段 mode 优先，legacy engine 向后兼容
	mode := strings.ToLower(strings.TrimSpace(config.Screenshot.Mode))
	engine := strings.ToLower(strings.TrimSpace(config.Screenshot.Engine))
	if mode == "" {
		// 从 legacy engine 推导 mode
		switch engine {
		case "extension":
			mode = "auto" // extension 用户通常期望 fallback
		default:
			mode = "cdp"
		}
	}
	config.Screenshot.Mode = mode

	// 推导 priority
	priority := strings.ToLower(strings.TrimSpace(config.Screenshot.Priority))
	if priority == "" {
		switch mode {
		case "cdp":
			priority = "cdp"
		case "extension":
			priority = "extension"
		case "auto":
			priority = "cdp"
		default:
			priority = "cdp"
		}
	}
	config.Screenshot.Priority = priority

	// 推导 fallback
	if config.Screenshot.Fallback == nil {
		fb := true
		if mode == "cdp" || mode == "extension" {
			fb = false
		}
		config.Screenshot.Fallback = &fb
	}
	if strings.TrimSpace(config.Screenshot.Extension.ListenAddr) == "" {
		config.Screenshot.Extension.ListenAddr = "127.0.0.1:19451"
	}
	if config.Screenshot.Extension.TokenTTLSeconds == 0 {
		config.Screenshot.Extension.TokenTTLSeconds = 600
	}
	if config.Screenshot.Extension.TaskTimeoutSeconds == 0 {
		config.Screenshot.Extension.TaskTimeoutSeconds = 30
	}
	if config.Screenshot.Extension.MaxConcurrency == 0 {
		config.Screenshot.Extension.MaxConcurrency = 5
	}
	if config.Screenshot.Extension.CallbackSignatureSkewSeconds == 0 {
		config.Screenshot.Extension.CallbackSignatureSkewSeconds = 300
	}
	if config.Screenshot.Extension.CallbackNonceTTLSeconds == 0 {
		config.Screenshot.Extension.CallbackNonceTTLSeconds = 600
	}
	if config.Screenshot.Timeout == 0 {
		config.Screenshot.Timeout = 30
	}
	if config.Screenshot.WindowWidth == 0 {
		config.Screenshot.WindowWidth = 1365
	}
	if config.Screenshot.WindowHeight == 0 {
		config.Screenshot.WindowHeight = 768
	}
	if config.Screenshot.WaitTime == 0 {
		config.Screenshot.WaitTime = 500
	}

	if strings.TrimSpace(config.Network.ProxyPool.Strategy) == "" {
		config.Network.ProxyPool.Strategy = "round_robin"
	}
	if config.Network.ProxyPool.FailureThreshold == 0 {
		config.Network.ProxyPool.FailureThreshold = 2
	}
	if config.Network.ProxyPool.CooldownSeconds == 0 {
		config.Network.ProxyPool.CooldownSeconds = 60
	}
	config.Network.ProxyPool.Proxies = normalizeProxyList(config.Network.ProxyPool.Proxies)

	if config.Distributed.HeartbeatTimeoutSeconds == 0 {
		config.Distributed.HeartbeatTimeoutSeconds = 30
	}
	if config.Distributed.MaxReassignAttempts == 0 {
		config.Distributed.MaxReassignAttempts = 1
	}
	if strings.TrimSpace(config.Distributed.Scheduler.Strategy) == "" {
		config.Distributed.Scheduler.Strategy = "health_load"
	}
	if config.Distributed.NodeAuthTokens == nil {
		config.Distributed.NodeAuthTokens = make(map[string]string)
	}

	// 默认 Web 配置
	if config.Web.Port == 0 {
		config.Web.Port = 8449
	}
	if config.Web.BindAddress == "" {
		config.Web.BindAddress = "127.0.0.1"
	}
	if len(config.Web.CORS.AllowedOrigins) == 0 {
		config.Web.CORS.AllowedOrigins = []string{"http://localhost:8449", "http://127.0.0.1:8449"}
	}
	if len(config.Web.CORS.AllowedMethods) == 0 {
		config.Web.CORS.AllowedMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	}
	if len(config.Web.CORS.AllowedHeaders) == 0 {
		config.Web.CORS.AllowedHeaders = []string{"Content-Type", "Authorization", "X-Admin-Token", "X-Requested-With", "X-WebSocket-Token"}
	}
	if config.Web.CORS.MaxAge == 0 {
		config.Web.CORS.MaxAge = 600
	}

	if config.Web.RateLimit.RequestsPerWindow == 0 {
		config.Web.RateLimit.RequestsPerWindow = 60
	}
	if config.Web.RateLimit.WindowSeconds == 0 {
		config.Web.RateLimit.WindowSeconds = 60
	}

	if config.Web.RequestLimits.MaxBodyBytes == 0 {
		config.Web.RequestLimits.MaxBodyBytes = 10 * 1024 * 1024
	}
	if config.Web.RequestLimits.MaxMultipartMemory == 0 {
		config.Web.RequestLimits.MaxMultipartMemory = 10 * 1024 * 1024
	}

	// 默认启用 Web 认证：如果未配置 admin_token，生成安全随机 token 并写入文件
	if strings.TrimSpace(config.Web.Auth.AdminToken) == "" {
		config.Web.Auth.AdminToken = generateSecureToken(32)
		config.Web.Auth.Enabled = true
		// 将 token 写入配置文件以便持久化，不输出到 stdout
		if err := m.saveTokenToConfig(config); err != nil {
			fmt.Printf("[config] WARNING: failed to save admin token to config file: %v\n", err)
		}
		fmt.Printf("[config] Generated admin token saved to config file.\n")
	} else if !config.Web.Auth.Enabled {
		config.Web.Auth.Enabled = true
	}

	// Web 认证验证：在 validate 函数中进行，这里只设置默认值
	// 注意：用户名和密码是可选的，如果没有配置将不启用表单登录

	// 默认定时任务配置
	if !config.Scheduler.Enabled {
		config.Scheduler.Enabled = true
	}
	if config.Scheduler.MaxHistory == 0 {
		config.Scheduler.MaxHistory = 500
	}

	// 默认缓存后端配置
	if strings.TrimSpace(config.Cache.Backend) == "" {
		config.Cache.Backend = "memory"
	}
	if strings.TrimSpace(config.Cache.Redis.Addr) == "" {
		config.Cache.Redis.Addr = "127.0.0.1:6379"
	}
	if strings.TrimSpace(config.Cache.Redis.Prefix) == "" {
		config.Cache.Redis.Prefix = "unimap:"
	}

	// 默认 Redis 连接池配置
	if config.Cache.Redis.PoolSize == 0 {
		config.Cache.Redis.PoolSize = 10
	}
	if config.Cache.Redis.MinIdleConns == 0 {
		config.Cache.Redis.MinIdleConns = 2
	}
	if config.Cache.Redis.MaxRetries == 0 {
		config.Cache.Redis.MaxRetries = 3
	}
	if config.Cache.Redis.DialTimeout == 0 {
		config.Cache.Redis.DialTimeout = 5000 // 5秒
	}
	if config.Cache.Redis.ReadTimeout == 0 {
		config.Cache.Redis.ReadTimeout = 3000 // 3秒
	}
	if config.Cache.Redis.WriteTimeout == 0 {
		config.Cache.Redis.WriteTimeout = 3000 // 3秒
	}
	if config.Cache.Redis.PoolTimeout == 0 {
		config.Cache.Redis.PoolTimeout = 4000 // 4秒
	}
	if config.Cache.Redis.ConnMaxLifetime == 0 {
		config.Cache.Redis.ConnMaxLifetime = 0 // 不限制
	}
	if config.Cache.Redis.ConnMaxIdleTime == 0 {
		config.Cache.Redis.ConnMaxIdleTime = 300000 // 5分钟
	}

	// 初始化引擎级别缓存配置（如果未设置）
	if config.Cache.Engines == nil {
		config.Cache.Engines = make(map[string]EngineCacheConfig)
	}

	// 为各引擎设置默认缓存配置
	engineDefaults := map[string]EngineCacheConfig{
		"quake":   {Enabled: true, TTL: 3600, MaxSize: 500},
		"zoomeye": {Enabled: true, TTL: 1800, MaxSize: 500}, // ZoomEye API 限制更严格
		"hunter":  {Enabled: true, TTL: 3600, MaxSize: 500},
		"fofa":    {Enabled: true, TTL: 1800, MaxSize: 500}, // FOFA 数据更新频繁
		"shodan":  {Enabled: true, TTL: 7200, MaxSize: 500}, // Shodan 数据相对稳定
	}

	for engine, defaultCfg := range engineDefaults {
		if _, exists := config.Cache.Engines[engine]; !exists {
			config.Cache.Engines[engine] = defaultCfg
		} else {
			// 合并配置：如果某个字段为零值，使用默认值
			cfg := config.Cache.Engines[engine]
			if cfg.TTL == 0 {
				cfg.TTL = defaultCfg.TTL
			}
			if cfg.MaxSize == 0 {
				cfg.MaxSize = defaultCfg.MaxSize
			}
			config.Cache.Engines[engine] = cfg
		}
	}
}

func normalizeProxyList(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		parts := strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t'
		})
		if len(parts) == 0 {
			parts = []string{item}
		}
		for _, part := range parts {
			proxy := strings.TrimSpace(part)
			if proxy == "" {
				continue
			}
			if _, exists := seen[proxy]; exists {
				continue
			}
			seen[proxy] = struct{}{}
			out = append(out, proxy)
		}
	}
	return out
}
