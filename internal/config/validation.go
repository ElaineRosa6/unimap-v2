package config

import (
	"fmt"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// validate 验证配置有效性
func (m *Manager) validate(config *Config) error {
	// 验证引擎配置
	if config.Engines.Quake.Enabled {
		if config.Engines.Quake.BaseURL == "" {
			return fmt.Errorf("quake engine enabled but base_url not set")
		}
		if config.Engines.Quake.QPS <= 0 {
			return fmt.Errorf("quake engine qps must be greater than 0")
		}
		if config.Engines.Quake.Timeout <= 0 {
			return fmt.Errorf("quake engine timeout must be greater than 0")
		}
	}

	if config.Engines.Zoomeye.Enabled {
		if config.Engines.Zoomeye.BaseURL == "" {
			return fmt.Errorf("zoomeye engine enabled but base_url not set")
		}
		if config.Engines.Zoomeye.QPS <= 0 {
			return fmt.Errorf("zoomeye engine qps must be greater than 0")
		}
		if config.Engines.Zoomeye.Timeout <= 0 {
			return fmt.Errorf("zoomeye engine timeout must be greater than 0")
		}
	}

	if config.Engines.Hunter.Enabled {
		if config.Engines.Hunter.BaseURL == "" {
			return fmt.Errorf("hunter engine enabled but base_url not set")
		}
		if config.Engines.Hunter.QPS <= 0 {
			return fmt.Errorf("hunter engine qps must be greater than 0")
		}
		if config.Engines.Hunter.Timeout <= 0 {
			return fmt.Errorf("hunter engine timeout must be greater than 0")
		}
	}

	if config.Engines.Fofa.Enabled {
		if !config.Engines.Fofa.UseWebAPI {
			if config.Engines.Fofa.APIKey == "" {
				return fmt.Errorf("fofa engine enabled but api_key not set")
			}
			if engine.FofaRequiresEmail(config.Engines.Fofa.BaseURL) && config.Engines.Fofa.Email == "" {
				return fmt.Errorf("fofa official API requires email")
			}
		}
		if config.Engines.Fofa.BaseURL == "" {
			return fmt.Errorf("fofa engine enabled but base_url not set")
		}
		if config.Engines.Fofa.WebURL == "" {
			return fmt.Errorf("fofa engine enabled but web_url not set")
		}
		if config.Engines.Fofa.QPS <= 0 {
			return fmt.Errorf("fofa engine qps must be greater than 0")
		}
		if config.Engines.Fofa.Timeout <= 0 {
			return fmt.Errorf("fofa engine timeout must be greater than 0")
		}
	}

	// 验证 Web 配置
	if config.Web.CORS.MaxAge < 0 {
		return fmt.Errorf("web cors max_age must be greater than or equal to 0")
	}
	if config.Web.RateLimit.RequestsPerWindow <= 0 {
		return fmt.Errorf("web rate_limit requests_per_window must be greater than 0")
	}
	if config.Web.RateLimit.WindowSeconds <= 0 {
		return fmt.Errorf("web rate_limit window_seconds must be greater than 0")
	}
	if config.Web.RequestLimits.MaxBodyBytes <= 0 {
		return fmt.Errorf("web request_limits max_body_bytes must be greater than 0")
	}
	if config.Web.RequestLimits.MaxMultipartMemory <= 0 {
		return fmt.Errorf("web request_limits max_multipart_memory_bytes must be greater than 0")
	}

	// Web 鉴权由 API Key 承担（web.auth.api_key_store），没有需要在此校验的开关。

	return nil
}
