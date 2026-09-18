package config

import (
	"fmt"
	"os"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

// Config 系统配置结构
type Config struct {
	Engines struct {
		Quake struct {
			Enabled bool     `yaml:"enabled"`
			APIKey  string   `yaml:"api_key"`
			BaseURL string   `yaml:"base_url"`
			QPS     int      `yaml:"qps"`
			Timeout int      `yaml:"timeout"`
			Cookies []Cookie `yaml:"cookies"`
		} `yaml:"quake"`
		Zoomeye struct {
			Enabled bool     `yaml:"enabled"`
			APIKey  string   `yaml:"api_key"`
			BaseURL string   `yaml:"base_url"`
			QPS     int      `yaml:"qps"`
			Timeout int      `yaml:"timeout"`
			Cookies []Cookie `yaml:"cookies"`
		} `yaml:"zoomeye"`
		Hunter struct {
			Enabled bool     `yaml:"enabled"`
			APIKey  string   `yaml:"api_key"`
			BaseURL string   `yaml:"base_url"`
			QPS     int      `yaml:"qps"`
			Timeout int      `yaml:"timeout"`
			Cookies []Cookie `yaml:"cookies"`
		} `yaml:"hunter"`
		Fofa struct {
			Enabled   bool     `yaml:"enabled"`
			APIKey    string   `yaml:"api_key"`
			Email     string   `yaml:"email"`
			BaseURL   string   `yaml:"base_url"`
			WebURL    string   `yaml:"web_url"`
			QPS       int      `yaml:"qps"`
			Timeout   int      `yaml:"timeout"`
			UseWebAPI bool     `yaml:"use_web_api"`
			Cookies   []Cookie `yaml:"cookies"`
		} `yaml:"fofa"`
		Shodan struct {
			Enabled bool   `yaml:"enabled"`
			APIKey  string `yaml:"api_key"`
			BaseURL string `yaml:"base_url"`
			QPS     int    `yaml:"qps"`
			Timeout int    `yaml:"timeout"`
		} `yaml:"shodan"`
	} `yaml:"engines"`

	// Web 配置
	Web struct {
		Port        int    `yaml:"port"`         // 监听端口
		BindAddress string `yaml:"bind_address"` // 监听地址
		CORS        struct {
			AllowedOrigins   []string `yaml:"allowed_origins"`
			AllowedMethods   []string `yaml:"allowed_methods"`
			AllowedHeaders   []string `yaml:"allowed_headers"`
			ExposedHeaders   []string `yaml:"exposed_headers"`
			AllowCredentials bool     `yaml:"allow_credentials"`
			MaxAge           int      `yaml:"max_age"`
		} `yaml:"cors"`
		RateLimit struct {
			Enabled           bool `yaml:"enabled"`
			RequestsPerWindow int  `yaml:"requests_per_window"`
			WindowSeconds     int  `yaml:"window_seconds"`
		} `yaml:"rate_limit"`
		RequestLimits struct {
			MaxBodyBytes       int64 `yaml:"max_body_bytes"`
			MaxMultipartMemory int64 `yaml:"max_multipart_memory_bytes"`
		} `yaml:"request_limits"`
		Auth struct {
			APIKeyStore       string `yaml:"api_key_store"`       // API Key 文件路径
			CredentialStore   string `yaml:"credential_store"`    // 加密引擎凭据文件
			CredentialKeyFile string `yaml:"credential_key_file"` // 本地 AES-256 密钥文件
		} `yaml:"auth"`
	} `yaml:"web"`

	// ICP 备案查询配置
	ICP struct {
		Enabled     bool   `yaml:"enabled"`
		BaseURL     string `yaml:"base_url"`     // ICP_Query 服务根地址
		APIKey      string `yaml:"api_key"`      // 上游 auth.enable=true 时使用
		Timeout     int    `yaml:"timeout"`      // 秒
		DefaultType string `yaml:"default_type"` // 未指定类型时使用，默认 web
	} `yaml:"icp"`

	// ProjectDiscovery 工具配置
	PDTools struct {
		Subfinder struct {
			Enabled    bool     `yaml:"enabled"`
			BinaryPath string   `yaml:"binary_path"`
			ExtraArgs  []string `yaml:"extra_args"`
			Timeout    int      `yaml:"timeout"`
		} `yaml:"subfinder"`
		Naabu struct {
			Enabled    bool     `yaml:"enabled"`
			BinaryPath string   `yaml:"binary_path"`
			ExtraArgs  []string `yaml:"extra_args"`
			Timeout    int      `yaml:"timeout"`
		} `yaml:"naabu"`
		Httpx struct {
			Enabled    bool     `yaml:"enabled"`
			BinaryPath string   `yaml:"binary_path"`
			ExtraArgs  []string `yaml:"extra_args"`
			Timeout    int      `yaml:"timeout"`
		} `yaml:"httpx"`
		Nuclei struct {
			Enabled    bool     `yaml:"enabled"`
			BinaryPath string   `yaml:"binary_path"`
			ExtraArgs  []string `yaml:"extra_args"`
			Timeout    int      `yaml:"timeout"`
		} `yaml:"nuclei"`
	} `yaml:"pdtools"`

	// 代理配置
	Proxy struct {
		Enabled bool   `yaml:"enabled"`
		HTTP    string `yaml:"http"`
		SOCKS5  string `yaml:"socks5"`
	} `yaml:"proxy"`

	// Persistence controls durable query-result snapshots.
	Persistence struct {
		Enabled       bool   `yaml:"enabled"`
		Directory     string `yaml:"directory"`
		RetentionDays int    `yaml:"retention_days"`
		MaxRecords    int    `yaml:"max_records"`
	} `yaml:"persistence"`
}

// Cookie Cookie配置
type Cookie struct {
	Name     string `yaml:"name"`
	Value    string `yaml:"value"`
	Domain   string `yaml:"domain"`
	Path     string `yaml:"path"`
	HTTPOnly bool   `yaml:"http_only"`
	Secure   bool   `yaml:"secure"`
}

// Manager 配置管理器
type Manager struct {
	config atomic.Pointer[Config]
	path   string
}

// NewManager 创建配置管理器
func NewManager(path string) *Manager {
	return &Manager{
		path: path,
	}
}

// Load 加载配置文件
func (m *Manager) Load() error {
	data, err := os.ReadFile(m.path)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("failed to unmarshal config: %w", err)
	}

	m.applyDefaults(&config)
	m.applyStorageDefaults(&config)
	m.resolveEnv(&config)

	if err := m.validate(&config); err != nil {
		return fmt.Errorf("config validation failed: %w", err)
	}

	m.config.Store(&config)
	return nil
}

// resolveEnv 和 ResolveEnv 方法已移至 env.go

// GetConfig 获取配置
func (m *Manager) GetConfig() *Config {
	return m.config.Load()
}

// applyDefaults 方法已移至 defaults.go

// validate 方法已移至 validation.go
