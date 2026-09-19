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
			Enabled     bool         `yaml:"enabled"`
			APIKey      string       `yaml:"api_key"`
			BaseURL     string       `yaml:"base_url"`
			QPS         int          `yaml:"qps"`
			Timeout     int          `yaml:"timeout"`
			QuotaGroup  string       `yaml:"quota_group"`
			Credentials []Credential `yaml:"credentials"`
		} `yaml:"quake"`
		Zoomeye struct {
			Enabled     bool         `yaml:"enabled"`
			APIKey      string       `yaml:"api_key"`
			BaseURL     string       `yaml:"base_url"`
			QPS         int          `yaml:"qps"`
			Timeout     int          `yaml:"timeout"`
			QuotaGroup  string       `yaml:"quota_group"`
			Credentials []Credential `yaml:"credentials"`
		} `yaml:"zoomeye"`
		Hunter struct {
			Enabled     bool         `yaml:"enabled"`
			APIKey      string       `yaml:"api_key"`
			BaseURL     string       `yaml:"base_url"`
			QPS         int          `yaml:"qps"`
			Timeout     int          `yaml:"timeout"`
			QuotaGroup  string       `yaml:"quota_group"`
			Credentials []Credential `yaml:"credentials"`
		} `yaml:"hunter"`
		Fofa struct {
			Enabled     bool         `yaml:"enabled"`
			APIKey      string       `yaml:"api_key"`
			Email       string       `yaml:"email"`
			BaseURL     string       `yaml:"base_url"`
			QPS         int          `yaml:"qps"`
			Timeout     int          `yaml:"timeout"`
			QuotaGroup  string       `yaml:"quota_group"`
			Credentials []Credential `yaml:"credentials"`
		} `yaml:"fofa"`
		Shodan struct {
			Enabled     bool         `yaml:"enabled"`
			APIKey      string       `yaml:"api_key"`
			BaseURL     string       `yaml:"base_url"`
			QPS         int          `yaml:"qps"`
			Timeout     int          `yaml:"timeout"`
			QuotaGroup  string       `yaml:"quota_group"`
			Credentials []Credential `yaml:"credentials"`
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
		// MaxConcurrent 是同时发往 ICP 上游的请求数；0 表示用内置默认值（1）。
		// 上游限流表现为无法与"确实没有备案"区分的空结果，所以默认串行。
		MaxConcurrent int `yaml:"max_concurrent"`
		// MinIntervalMS 是两次上游请求之间的最小间隔（毫秒），按客户端共享；
		// 0 表示用内置默认值（1000）。
		MinIntervalMS int `yaml:"min_interval_ms"`
	} `yaml:"icp"`

	// Fengniao 是风鸟（Riskbird）企业查询接口的配置。凭据走 URL 参数 apikey，
	// 额度按账号计算：同一账号的多把 Key 共用一份日额度。
	Fengniao struct {
		Enabled bool   `yaml:"enabled"`
		BaseURL string `yaml:"base_url"` // 生产地址 https://m.riskbird.com/prod-qbb-api
		APIKey  string `yaml:"api_key"`
		Timeout int    `yaml:"timeout"` // 秒
		// Credentials 是备用凭据槽位，语义与空间搜索引擎一致：按书写顺序排在
		// api_key 之后，只有前一把被上游拒绝（apikey 不合法）或额度耗尽时才轮到。
		Credentials []Credential `yaml:"credentials"`
	} `yaml:"fengniao"`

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
	// Browser 是抓取"渲染后 DOM"用的本机浏览器配置。爱企查这类页面：数据在登录态
	// 之后、由前端异步渲染，所以交给浏览器去取，Cookie 留在浏览器自己手里。
	Browser struct {
		Enabled bool `yaml:"enabled"`
		// ChromePath 留空时按平台默认路径查找 Chrome/Edge，再退到 PATH。
		ChromePath string `yaml:"chrome_path"`
		// ProfileDir 是登录态所在的 Chrome 用户数据目录，必须已经存在（先用它启动
		// 一次浏览器并登录目标站点）。留空时抓取直接拒绝：新建一个空 profile 去请求
		// 目标站点，等于发一次不带 Cookie 的请求。
		ProfileDir string `yaml:"profile_dir"`
		// VirtualTimeBudgetMS 是 dump DOM 前推进的虚拟时间，0 用内置默认值。
		VirtualTimeBudgetMS int `yaml:"virtual_time_budget_ms"`
		// Timeout 是一次抓取的总预算（秒），0 用内置默认值。
		Timeout int `yaml:"timeout"`
		// MaxOutputBytes 是单页 DOM 的上限，超过报错而不是截断，0 用内置默认值。
		MaxOutputBytes int64 `yaml:"max_output_bytes"`
	} `yaml:"browser"`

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

// Credential 是配置文件里的一个池成员。
//
// 它和引擎结构体上的 api_key 是两种东西：api_key 是 legacy 槽位，旧接口
// （/api/v2/auth/{engine}/apikey）改的就是它；credentials 里的每一项都是一个
// 独立槽位，按书写顺序参与选择。二者可以同时存在，顺序是 legacy 槽位在前、
// credentials 依次在后，互不覆盖。
type Credential struct {
	// ID 是可选的稳定槽位标识。留空时按 "engine#序号" 生成；填了就按填的来，
	// 跨重启保持不变，池子的冷却记忆因此认得出同一把 Key。
	ID     string `yaml:"id"`
	APIKey string `yaml:"api_key"`
	// Email 只对需要账号邮箱的引擎（官方 FOFA）有意义。
	Email string `yaml:"email"`
	// Account 是可选归属信息，仅用于说明这份凭据属于哪个账号。
	Account string `yaml:"account"`
	// QuotaGroup 给"共用同一份额度"的成员命名。同组的成员中有一个被限流或
	// 被判额度耗尽时，池子会跳过整组，不会靠换同组另一把 Key 把同一笔账再花
	// 一遍。留空表示范围未知，池子退回有限次尝试。
	QuotaGroup string `yaml:"quota_group"`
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
