package proxy

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"
)

// Config 代理配置
type Config struct {
	Enabled bool              `yaml:"enabled"`
	HTTP    string            `yaml:"http"`
	SOCKS5  string            `yaml:"socks5"`
	Engines map[string]string `yaml:"engines"`  // 按引擎分别配置
	PDTools map[string]string `yaml:"pdtools"`  // 按工具分别配置
}

// Manager 代理管理器
type Manager struct {
	config Config
	mu     sync.RWMutex
}

// NewManager 创建代理管理器
func NewManager(config Config) *Manager {
	return &Manager{
		config: config,
	}
}

// IsEnabled 是否启用代理
func (m *Manager) IsEnabled() bool {
	return m.config.Enabled && (m.config.HTTP != "" || m.config.SOCKS5 != "")
}

// GetProxyURL 获取代理 URL
func (m *Manager) GetProxyURL() string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.config.HTTP != "" {
		return m.config.HTTP
	}
	if m.config.SOCKS5 != "" {
		return m.config.SOCKS5
	}
	return ""
}

// GetEngineProxy 获取引擎专用代理
func (m *Manager) GetEngineProxy(engine string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if proxy, ok := m.config.Engines[engine]; ok {
		return proxy
	}
	return m.GetProxyURL()
}

// GetPDToolProxy 获取工具专用代理
func (m *Manager) GetPDToolProxy(tool string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if proxy, ok := m.config.PDTools[tool]; ok {
		return proxy
	}
	return m.GetProxyURL()
}

// GetHTTPTransport 获取 HTTP 传输层（带代理）
func (m *Manager) GetHTTPTransport() *http.Transport {
	if !m.IsEnabled() {
		return http.DefaultTransport.(*http.Transport)
	}

	proxyURL := m.GetProxyURL()
	if proxyURL == "" {
		return http.DefaultTransport.(*http.Transport)
	}

	parsedURL, err := url.Parse(proxyURL)
	if err != nil {
		return http.DefaultTransport.(*http.Transport)
	}

	return &http.Transport{
		Proxy: http.ProxyURL(parsedURL),
	}
}

// GetEngineHTTPTransport 获取引擎专用 HTTP 传输层
func (m *Manager) GetEngineHTTPTransport(engine string) *http.Transport {
	if !m.IsEnabled() {
		return http.DefaultTransport.(*http.Transport)
	}

	proxyURL := m.GetEngineProxy(engine)
	if proxyURL == "" {
		return http.DefaultTransport.(*http.Transport)
	}

	parsedURL, err := url.Parse(proxyURL)
	if err != nil {
		return http.DefaultTransport.(*http.Transport)
	}

	return &http.Transport{
		Proxy: http.ProxyURL(parsedURL),
	}
}

// GetPDToolArgs 获取工具代理参数
func (m *Manager) GetPDToolArgs(tool string) []string {
	if !m.IsEnabled() {
		return nil
	}

	proxyURL := m.GetPDToolProxy(tool)
	if proxyURL == "" {
		return nil
	}

	// 根据代理类型返回参数
	parsedURL, err := url.Parse(proxyURL)
	if err != nil {
		return nil
	}

	switch parsedURL.Scheme {
	case "http", "https":
		return []string{"-proxy", proxyURL}
	case "socks5":
		return []string{"-proxy", proxyURL}
	default:
		return nil
	}
}

// UpdateConfig 更新配置
func (m *Manager) UpdateConfig(config Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config = config
}

// GetProxyInfo 获取代理信息（不暴露凭证）
func (m *Manager) GetProxyInfo() map[string]interface{} {
	m.mu.RLock()
	defer m.mu.RUnlock()

	info := map[string]interface{}{
		"enabled": m.config.Enabled,
		"http":    stripCredentials(m.config.HTTP),
		"socks5":  stripCredentials(m.config.SOCKS5),
	}

	if len(m.config.Engines) > 0 {
		sanitized := make(map[string]string)
		for k, v := range m.config.Engines {
			sanitized[k] = stripCredentials(v)
		}
		info["engines"] = sanitized
	}
	if len(m.config.PDTools) > 0 {
		sanitized := make(map[string]string)
		for k, v := range m.config.PDTools {
			sanitized[k] = stripCredentials(v)
		}
		info["pdtools"] = sanitized
	}

	return info
}

// stripCredentials removes userinfo from URL string
func stripCredentials(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if u.User != nil {
		u.User = nil
	}
	return u.String()
}

// Validate 验证配置
func (m *Manager) Validate() error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.config.Enabled {
		return nil
	}

	if m.config.HTTP == "" && m.config.SOCKS5 == "" {
		return fmt.Errorf("proxy enabled but no proxy URL configured")
	}

	// 验证 HTTP 代理格式
	if m.config.HTTP != "" {
		if _, err := url.Parse(m.config.HTTP); err != nil {
			return fmt.Errorf("invalid HTTP proxy URL: %w", err)
		}
	}

	// 验证 SOCKS5 代理格式
	if m.config.SOCKS5 != "" {
		if _, err := url.Parse(m.config.SOCKS5); err != nil {
			return fmt.Errorf("invalid SOCKS5 proxy URL: %w", err)
		}
	}

	return nil
}
