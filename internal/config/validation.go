package config

import (
	"fmt"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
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
		// 有凭据列表时，api_key 可以为空：池子里的成员同样能完成查询。
		// 两者都没有才是配置残缺。
		if strings.TrimSpace(config.Engines.Fofa.APIKey) == "" && !hasListedCredential(config.Engines.Fofa.Credentials) {
			return fmt.Errorf("fofa engine enabled but api_key not set")
		}
		if engine.FofaRequiresEmail(config.Engines.Fofa.BaseURL) {
			if strings.TrimSpace(config.Engines.Fofa.APIKey) != "" && strings.TrimSpace(config.Engines.Fofa.Email) == "" {
				return fmt.Errorf("fofa official API requires email")
			}
			for index, credential := range config.Engines.Fofa.Credentials {
				if strings.TrimSpace(credential.Email) == "" {
					return fmt.Errorf("fofa official API requires email for credentials[%d]", index)
				}
			}
		}
		if config.Engines.Fofa.BaseURL == "" {
			return fmt.Errorf("fofa engine enabled but base_url not set")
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

	if err := validateCredentialLists(config); err != nil {
		return err
	}
	if config.ICP.Enabled {
		// 限流参数只有非负值有意义。负数在这里被拒绝，而不是让 limiter 静默
		// 换成默认值：配置写错了就该在启动时看到，而不是以为改的生效了。
		if config.ICP.MaxConcurrent < 0 {
			return fmt.Errorf("icp.max_concurrent must not be negative")
		}
		if config.ICP.MinIntervalMS < 0 {
			return fmt.Errorf("icp.min_interval_ms must not be negative")
		}
	}

	if config.Fengniao.Enabled {
		// 与空间搜索引擎同一条规则：有凭据列表时 api_key 可以为空，两者都没有
		// 才是配置残缺。base_url 留空会用内置的生产地址，不算残缺。
		if strings.TrimSpace(config.Fengniao.APIKey) == "" && !hasListedCredential(config.Fengniao.Credentials) {
			return fmt.Errorf("fengniao enabled but api_key not set")
		}
	}

	return nil
}

// hasListedCredential 报告凭据列表里是否有至少一项带 Key 的成员。
func hasListedCredential(credentials []Credential) bool {
	for _, credential := range credentials {
		if strings.TrimSpace(credential.APIKey) != "" {
			return true
		}
	}
	return false
}

// validateCredentialLists 检查各引擎的 credentials 列表。槽位 id 重复会让
// "哪把 Key 正在冷却"无从回答；空槽位只会被运行期静默丢弃。这两类问题都应该
// 在配置加载时就被拒绝，而不是等到查询失败。
func validateCredentialLists(config *Config) error {
	engines := []struct {
		name        string
		credentials []Credential
	}{
		{"quake", config.Engines.Quake.Credentials},
		{"zoomeye", config.Engines.Zoomeye.Credentials},
		{"hunter", config.Engines.Hunter.Credentials},
		{"fofa", config.Engines.Fofa.Credentials},
		{"shodan", config.Engines.Shodan.Credentials},
		{"fengniao", config.Fengniao.Credentials},
	}
	for _, entry := range engines {
		// legacy 槽位是旧接口约定的位置；列表里再出现同一个 id，会让"这个槽位
		// 是谁"没有答案。
		seen := map[string]bool{credentials.LegacyCredentialID(entry.name): true}
		for index, credential := range entry.credentials {
			if strings.TrimSpace(credential.APIKey) == "" {
				return fmt.Errorf("%s engine credentials[%d] must set api_key", entry.name, index)
			}
			id := strings.TrimSpace(credential.ID)
			if id == "" {
				id = fmt.Sprintf("%s#%d", entry.name, index)
			}
			if seen[id] {
				return fmt.Errorf("%s engine credentials has duplicate id %q", entry.name, id)
			}
			seen[id] = true
		}
	}
	return nil
}
