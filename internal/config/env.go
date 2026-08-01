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

	// 解析ZoomEye配置
	config.Engines.Zoomeye.APIKey = m.ResolveEnv(config.Engines.Zoomeye.APIKey)
	config.Engines.Zoomeye.BaseURL = m.ResolveEnv(config.Engines.Zoomeye.BaseURL)

	// 解析Hunter配置
	config.Engines.Hunter.APIKey = m.ResolveEnv(config.Engines.Hunter.APIKey)
	config.Engines.Hunter.BaseURL = m.ResolveEnv(config.Engines.Hunter.BaseURL)

	// 解析FOFA配置
	config.Engines.Fofa.APIKey = m.ResolveEnv(config.Engines.Fofa.APIKey)
	config.Engines.Fofa.Email = m.ResolveEnv(config.Engines.Fofa.Email)
	config.Engines.Fofa.BaseURL = m.ResolveEnv(config.Engines.Fofa.BaseURL)
	config.Engines.Fofa.WebURL = m.ResolveEnv(config.Engines.Fofa.WebURL)

	// 解析系统配置
	config.System.UserAgent = m.ResolveEnv(config.System.UserAgent)

	// 解析截图配置
	config.Screenshot.ChromePath = m.ResolveEnv(config.Screenshot.ChromePath)
	config.Screenshot.ProxyServer = m.ResolveEnv(config.Screenshot.ProxyServer)
	config.Screenshot.ChromeUserDataDir = m.ResolveEnv(config.Screenshot.ChromeUserDataDir)
	config.Screenshot.ChromeProfileDir = m.ResolveEnv(config.Screenshot.ChromeProfileDir)
	config.Screenshot.ChromeRemoteDebugURL = m.ResolveEnv(config.Screenshot.ChromeRemoteDebugURL)
	config.Screenshot.ChromeRemoteDebugAddress = m.ResolveEnv(config.Screenshot.ChromeRemoteDebugAddress)
	config.Screenshot.Engine = m.ResolveEnv(config.Screenshot.Engine)
	config.Screenshot.Mode = m.ResolveEnv(config.Screenshot.Mode)
	config.Screenshot.Priority = m.ResolveEnv(config.Screenshot.Priority)
	config.Screenshot.Extension.ListenAddr = m.ResolveEnv(config.Screenshot.Extension.ListenAddr)
	for i := range config.Network.ProxyPool.Proxies {
		config.Network.ProxyPool.Proxies[i] = m.ResolveEnv(config.Network.ProxyPool.Proxies[i])
	}
	config.Distributed.AdminToken = m.ResolveEnv(config.Distributed.AdminToken)
	config.Web.Auth.AdminToken = m.ResolveEnv(config.Web.Auth.AdminToken)
	config.Web.Auth.APIKeyStore = m.ResolveEnv(config.Web.Auth.APIKeyStore)
	config.Web.Auth.CredentialStore = m.ResolveEnv(config.Web.Auth.CredentialStore)
	config.Web.Auth.CredentialKeyFile = m.ResolveEnv(config.Web.Auth.CredentialKeyFile)
	config.Persistence.Directory = m.ResolveEnv(config.Persistence.Directory)

	// 解析缓存配置
	config.Cache.Backend = m.ResolveEnv(config.Cache.Backend)
	config.Cache.Redis.Addr = m.ResolveEnv(config.Cache.Redis.Addr)
	config.Cache.Redis.Password = m.ResolveEnv(config.Cache.Redis.Password)
	config.Cache.Redis.Prefix = m.ResolveEnv(config.Cache.Redis.Prefix)
}

// ResolveEnv 解析环境变量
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
