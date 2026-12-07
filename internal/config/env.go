package config

import (
	"os"
	"strings"
)

// resolveEnv 解析配置中的环境变量
func (m *Manager) resolveEnv(config *Config) {
	for _, cfg := range []*EngineConfig{
		&config.Engines.Quake,
		&config.Engines.Zoomeye,
		&config.Engines.Hunter,
		&config.Engines.Fofa.EngineConfig,
		&config.Engines.Shodan,
		&config.Censys,
		&config.DayDayMap,
		&config.GitHub,
	} {
		cfg.APIKey = m.ResolveEnv(cfg.APIKey)
		cfg.BaseURL = m.ResolveEnv(cfg.BaseURL)
		m.resolveCredentialEnv(cfg.Credentials)
	}
	config.Engines.Fofa.Email = m.ResolveEnv(config.Engines.Fofa.Email)

	config.ICP.BaseURL = m.ResolveEnv(config.ICP.BaseURL)
	config.ICP.APIKey = m.ResolveEnv(config.ICP.APIKey)

	config.Fengniao.BaseURL = m.ResolveEnv(config.Fengniao.BaseURL)
	config.Fengniao.APIKey = m.ResolveEnv(config.Fengniao.APIKey)
	m.resolveCredentialEnv(config.Fengniao.Credentials)

	config.System.UserAgent = m.ResolveEnv(config.System.UserAgent)

	config.Proxy.HTTP = m.ResolveEnv(config.Proxy.HTTP)
	config.Proxy.SOCKS5 = m.ResolveEnv(config.Proxy.SOCKS5)

	config.Web.Auth.APIKeyStore = m.ResolveEnv(config.Web.Auth.APIKeyStore)
	config.Web.Auth.CredentialStore = m.ResolveEnv(config.Web.Auth.CredentialStore)
	config.Web.Auth.CredentialKeyFile = m.ResolveEnv(config.Web.Auth.CredentialKeyFile)
	config.Persistence.Directory = m.ResolveEnv(config.Persistence.Directory)
	config.PDTools.Nuclei.TemplatesDir = m.ResolveEnv(config.PDTools.Nuclei.TemplatesDir)
}

// ResolveEnv 解析环境变量
// resolveCredentialEnv 解析凭据列表里的环境变量。列表成员和 api_key 一样支持
// $VAR 与 ${VAR}：否则"第二把 Key 放进环境变量"会成为配置里唯一做不到的事。
func (m *Manager) resolveCredentialEnv(credentials []Credential) {
	for index := range credentials {
		credentials[index].APIKey = m.ResolveEnv(credentials[index].APIKey)
		credentials[index].Email = m.ResolveEnv(credentials[index].Email)
		credentials[index].QuotaGroup = m.ResolveEnv(credentials[index].QuotaGroup)
	}
}

func (m *Manager) ResolveEnv(value string) string {
	// 检查是否包含环境变量
	if strings.HasPrefix(value, "$") {
		envName := strings.TrimPrefix(value, "$")
		if envValue := os.Getenv(envName); envValue != "" {
			return envValue
		}
	}
	// 检查是否包含${}格式的环境变量
	if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
		envName := strings.TrimSuffix(strings.TrimPrefix(value, "${"), "}")
		if envValue := os.Getenv(envName); envValue != "" {
			return envValue
		}
	}
	return value
}
