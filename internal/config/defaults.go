package config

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
	if config.Web.RequestLimits.MaxMultipartMemory == 0 {
		config.Web.RequestLimits.MaxMultipartMemory = 10 * 1024 * 1024
	}

	// Web 鉴权由 API Key（web.auth.api_key_store）承担，见 auth.AuthMiddleware。
	// 用户名/密码表单登录与 admin_token 没有运行时消费者，已从配置面移除。

}
