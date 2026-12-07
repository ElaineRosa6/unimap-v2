package config

import "github.com/ElaineRosa6/unimap-v2/internal/engine"

// DefaultMaxConcurrentEngineQueries 是 system.max_concurrent 的内置默认值：
// 一次综合查询最多同时问 7 台引擎，默认值不掐这个扇出。
const DefaultMaxConcurrentEngineQueries = 8

// applyDefaults 应用默认值
func (m *Manager) applyDefaults(config *Config) {
	// 默认引擎配置（QPS 保守取值避免主动撞限流，可按需覆盖）
	for _, spec := range []struct {
		cfg     *EngineConfig
		baseURL string
		qps     int
	}{
		{&config.Engines.Quake, "https://quake.360.net/api", 5},
		{&config.Engines.Zoomeye, "https://api.zoomeye.org", 3},
		{&config.Engines.Hunter, "https://hunter.qianxin.com", 5},
		{&config.Engines.Fofa.EngineConfig, "https://fofa.info", 3},
		{&config.Engines.Shodan, "https://api.shodan.io", 1},
		{&config.Censys, "https://api.platform.censys.io", 1},
		{&config.DayDayMap, "https://www.daydaymap.com", 3},
		{&config.GitHub, "https://api.github.com", 1},
	} {
		if spec.cfg.BaseURL == "" {
			spec.cfg.BaseURL = spec.baseURL
		}
		if spec.cfg.QPS == 0 {
			spec.cfg.QPS = spec.qps
		}
		if spec.cfg.Timeout == 0 {
			spec.cfg.Timeout = 30
		}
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
		config.Web.CORS.AllowedHeaders = []string{"Content-Type", "Authorization", "X-Requested-With", "X-WebSocket-Token"}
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
	// 进程级旋钮的默认值。max_concurrent 取 8：一次综合查询最多同时问 7 台
	// 引擎，默认值不掐这个扇出，只约束多个请求同时打上游时的总量。
	// retry_attempts 保持 0（不重试），要开由使用者显式开。
	// user_agent 用本服务的标识，比 resty 的默认 UA 更能说明来源。
	if config.System.MaxConcurrent == 0 {
		config.System.MaxConcurrent = DefaultMaxConcurrentEngineQueries
	}
	if config.System.UserAgent == "" {
		config.System.UserAgent = engine.DefaultUserAgent
	}

	// HTTP 服务器超时。WriteTimeout 默认 300 秒，与 aggressive 模式的默认整轮
	// 预算对齐：查询在写出第一个字节之前要跑完端口验证、标注与 PDTools，写超时
	// 小于这个预算会把合法请求截断。调大 mode_timeouts.aggressive 时要一起调它。
	if config.Web.Server.ReadHeaderTimeout == 0 {
		config.Web.Server.ReadHeaderTimeout = 10
	}
	if config.Web.Server.WriteTimeout == 0 {
		config.Web.Server.WriteTimeout = 300
	}
	if config.Web.Server.IdleTimeout == 0 {
		config.Web.Server.IdleTimeout = 120
	}

	// 四种工作流模式的整轮超时（秒）。aggressive 默认 300 秒：它要跑端口验证、
	// 标注与 PDTools，慢一点是正常的；stealth 只问一台引擎，30 秒足够。
	if config.System.ModeTimeouts.Passive == 0 {
		config.System.ModeTimeouts.Passive = 60
	}
	if config.System.ModeTimeouts.Active == 0 {
		config.System.ModeTimeouts.Active = 120
	}
	if config.System.ModeTimeouts.Aggressive == 0 {
		config.System.ModeTimeouts.Aggressive = 300
	}
	if config.System.ModeTimeouts.Stealth == 0 {
		config.System.ModeTimeouts.Stealth = 30
	}
	// 查询缓存：5 分钟 TTL、200 条容量。
	if config.System.QueryCache.TTLSeconds == 0 {
		config.System.QueryCache.TTLSeconds = 300
	}
	if config.System.QueryCache.MaxEntries == 0 {
		config.System.QueryCache.MaxEntries = 200
	}
	// 异步任务：同时保留 200 个，默认 5 分钟截止。
	if config.System.AsyncQuery.MaxTasks == 0 {
		config.System.AsyncQuery.MaxTasks = 200
	}
	if config.System.AsyncQuery.TimeoutSeconds == 0 {
		config.System.AsyncQuery.TimeoutSeconds = 300
	}
	// 凭据池：一次逻辑操作最多试 3 把；限流退避 30 秒、凭据被拒 10 分钟、
	// 额度耗尽 5 分钟。
	if config.System.CredentialPool.MaxAttempts == 0 {
		config.System.CredentialPool.MaxAttempts = 3
	}
	if config.System.CredentialPool.RateLimitCooldownSeconds == 0 {
		config.System.CredentialPool.RateLimitCooldownSeconds = 30
	}
	if config.System.CredentialPool.InvalidCooldownSeconds == 0 {
		config.System.CredentialPool.InvalidCooldownSeconds = 600
	}
	if config.System.CredentialPool.QuotaCooldownSeconds == 0 {
		config.System.CredentialPool.QuotaCooldownSeconds = 300
	}
	// aggressive 模式的 PDTools 富化默认只处理前 3 个目标：subfinder 每个目标
	// 都是一次外部进程调用，全量富化会把整轮预算耗在枚举上。
	if config.System.PDToolsEnrichMaxTargets == 0 {
		config.System.PDToolsEnrichMaxTargets = 3
	}

	// 端口验证与可达性探测参数。
	if config.Verifier.ConnectTimeoutSeconds == 0 {
		config.Verifier.ConnectTimeoutSeconds = 5
	}
	if config.Verifier.ReadTimeoutSeconds == 0 {
		config.Verifier.ReadTimeoutSeconds = 3
	}
	if config.Verifier.Concurrency == 0 {
		config.Verifier.Concurrency = 100
	}
	if config.Verifier.RateLimitMS == 0 {
		config.Verifier.RateLimitMS = 10
	}
	if config.Reachability.TimeoutSeconds == 0 {
		config.Reachability.TimeoutSeconds = 10
	}
	if config.Reachability.Concurrency == 0 {
		config.Reachability.Concurrency = 8
	}
	if config.Reachability.MaxDomains == 0 {
		config.Reachability.MaxDomains = 200
	}

	// 日志：有文件路径时默认轮转（lumberjack 的 100MB / 10 个 / 30 天）。
	if config.Logging.File != "" && config.Logging.Rotate == nil {
		enabled := true
		config.Logging.Rotate = &enabled
	}
	if config.Logging.MaxSizeMB == 0 {
		config.Logging.MaxSizeMB = 100
	}
	if config.Logging.MaxBackups == 0 {
		config.Logging.MaxBackups = 10
	}
	if config.Logging.MaxAgeDays == 0 {
		config.Logging.MaxAgeDays = 30
	}
	if config.Logging.BufferSize == 0 {
		config.Logging.BufferSize = 1024
	}

	// Web 鉴权由 API Key（web.auth.api_key_store）承担，见 auth.AuthMiddleware。
	// 用户名/密码表单登录与 admin_token 没有运行时消费者，已从配置面移除。

}
