package config

import (
	"os"
	"strings"
)

// resolveEnv 解析配置中的环境变量
func (m *Manager) resolveEnv(config *Config) {
	// 解析Quake配置
	config.Engines.Quake.APIKey = m.ResolveEnv(config.Engines.Quake.APIKey)
	config.Engines.Quake.BaseURL = m.ResolveEnv(config.Engines.Quake.BaseURL)
	m.resolveCredentialEnv(config.Engines.Quake.Credentials)

	// 解析ZoomEye配置
	config.Engines.Zoomeye.APIKey = m.ResolveEnv(config.Engines.Zoomeye.APIKey)
	config.Engines.Zoomeye.BaseURL = m.ResolveEnv(config.Engines.Zoomeye.BaseURL)
	m.resolveCredentialEnv(config.Engines.Zoomeye.Credentials)

	// 解析Hunter配置
	config.Engines.Hunter.APIKey = m.ResolveEnv(config.Engines.Hunter.APIKey)
	config.Engines.Hunter.BaseURL = m.ResolveEnv(config.Engines.Hunter.BaseURL)
	m.resolveCredentialEnv(config.Engines.Hunter.Credentials)

	// 解析FOFA配置
	config.Engines.Fofa.APIKey = m.ResolveEnv(config.Engines.Fofa.APIKey)
	config.Engines.Fofa.Email = m.ResolveEnv(config.Engines.Fofa.Email)
	config.Engines.Fofa.BaseURL = m.ResolveEnv(config.Engines.Fofa.BaseURL)
	m.resolveCredentialEnv(config.Engines.Fofa.Credentials)

	// 空间搜索引擎只有 API Key 一条通道，Shodan 同样可以有多个 Key。
	config.Engines.Shodan.APIKey = m.ResolveEnv(config.Engines.Shodan.APIKey)
	m.resolveCredentialEnv(config.Engines.Shodan.Credentials)

	config.ICP.BaseURL = m.ResolveEnv(config.ICP.BaseURL)
	config.ICP.APIKey = m.ResolveEnv(config.ICP.APIKey)

	config.Fengniao.BaseURL = m.ResolveEnv(config.Fengniao.BaseURL)
	config.Fengniao.APIKey = m.ResolveEnv(config.Fengniao.APIKey)
	m.resolveCredentialEnv(config.Fengniao.Credentials)

	config.Web.Auth.APIKeyStore = m.ResolveEnv(config.Web.Auth.APIKeyStore)
	config.Web.Auth.CredentialStore = m.ResolveEnv(config.Web.Auth.CredentialStore)
	config.Web.Auth.CredentialKeyFile = m.ResolveEnv(config.Web.Auth.CredentialKeyFile)
	config.Persistence.Directory = m.ResolveEnv(config.Persistence.Directory)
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
