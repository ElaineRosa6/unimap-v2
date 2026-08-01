package config

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"golang.org/x/crypto/bcrypt"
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

	// 系统配置
	System struct {
		MaxConcurrent        int    `yaml:"max_concurrent"`
		CacheTTL             int    `yaml:"cache_ttl"`
		CacheMaxSize         int    `yaml:"cache_max_size"`
		CacheCleanupInterval int    `yaml:"cache_cleanup_interval"`
		RetryAttempts        int    `yaml:"retry_attempts"`
		UserAgent            string `yaml:"user_agent"`
	} `yaml:"system"`

	// 日志配置
	Log struct {
		Level    string `yaml:"level"`    // debug, info, warn, error, fatal
		Encoding string `yaml:"encoding"` // console, json
		File     string `yaml:"file"`     // 可选的日志文件路径
	} `yaml:"log"`

	// 截图配置（已弃用 - 相关模块已移除）
	// 保留配置结构以保持向后兼容性，后续版本将完全移除
	// Deprecated: Screenshot 配置已弃用，请勿使用
	Screenshot struct {
		Enabled                  bool   `yaml:"enabled"`
		Engine                   string `yaml:"engine"`   // legacy: "cdp" or "extension"
		Mode                     string `yaml:"mode"`     // new: "auto"|"cdp"|"extension"
		Priority                 string `yaml:"priority"` // new: "cdp"|"extension" (for auto mode)
		Fallback                 *bool  `yaml:"fallback"` // new: explicit fallback toggle
		BaseDir                  string `yaml:"base_dir"`
		ChromePath               string `yaml:"chrome_path"`
		ProxyServer              string `yaml:"proxy_server"`
		ChromeUserDataDir        string `yaml:"chrome_user_data_dir"`
		ChromeProfileDir         string `yaml:"chrome_profile_dir"`
		ChromeRemoteDebugURL     string `yaml:"chrome_remote_debug_url"`
		ChromeRemoteDebugAddress string `yaml:"chrome_remote_debug_address"`
		Extension                struct {
			Enabled                      bool   `yaml:"enabled"`
			ListenAddr                   string `yaml:"listen_addr"`
			PairingRequired              bool   `yaml:"pairing_required"`
			TokenTTLSeconds              int    `yaml:"token_ttl_seconds"`
			TaskTimeoutSeconds           int    `yaml:"task_timeout_seconds"`
			MaxConcurrency               int    `yaml:"max_concurrency"`
			CallbackSignatureRequired    bool   `yaml:"callback_signature_required"`
			CallbackSignatureSkewSeconds int    `yaml:"callback_signature_skew_seconds"`
			CallbackNonceTTLSeconds      int    `yaml:"callback_nonce_ttl_seconds"`
			FallbackToCDP                bool   `yaml:"fallback_to_cdp"`
		} `yaml:"extension"`
		Headless     *bool `yaml:"headless"`
		Timeout      int   `yaml:"timeout"`
		WindowWidth  int   `yaml:"window_width"`
		WindowHeight int   `yaml:"window_height"`
		WaitTime     int   `yaml:"wait_time"`
		// 自动截图配置
		AutoCapture struct {
			Enabled              bool `yaml:"enabled"`
			CaptureSearchResults bool `yaml:"capture_search_results"`
			CaptureTargets       bool `yaml:"capture_targets"`
		} `yaml:"auto_capture"`
	} `yaml:"screenshot"`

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
			Enabled           bool   `yaml:"enabled"`             // 是否启用 Web 鉴权
			AdminToken        string `yaml:"admin_token"`         // 管理端点 token
			Username          string `yaml:"username"`            // 登录用户名
			PasswordHash      string `yaml:"password_hash"`       // 登录密码 bcrypt 哈希
			APIKeyStore       string `yaml:"api_key_store"`       // API Key 文件路径
			CredentialStore   string `yaml:"credential_store"`    // 加密引擎凭据文件
			CredentialKeyFile string `yaml:"credential_key_file"` // 本地 AES-256 密钥文件
		} `yaml:"auth"`
	} `yaml:"web"`

	// Network 配置
	Network struct {
		ProxyPool struct {
			Enabled             bool     `yaml:"enabled"`
			Strategy            string   `yaml:"strategy"`
			Proxies             []string `yaml:"proxies"`
			FailureThreshold    int      `yaml:"failure_threshold"`
			CooldownSeconds     int      `yaml:"cooldown_seconds"`
			AllowDirectFallback bool     `yaml:"allow_direct_fallback"`
		} `yaml:"proxy_pool"`
	} `yaml:"network"`

	// Distributed 配置
	Distributed struct {
		Enabled                 bool              `yaml:"enabled"`
		HeartbeatTimeoutSeconds int               `yaml:"heartbeat_timeout_seconds"`
		MaxReassignAttempts     int               `yaml:"max_reassign_attempts"`
		AdminToken              string            `yaml:"admin_token"`
		NodeAuthTokens          map[string]string `yaml:"node_auth_tokens"`
		Scheduler               struct {
			Strategy string `yaml:"strategy"`
		} `yaml:"scheduler"`
	} `yaml:"distributed"`

	// Alerting 告警配置
	Alerting struct {
		Webhook struct {
			Enabled   bool   `yaml:"enabled"`
			URL       string `yaml:"url"`
			AuthToken string `yaml:"auth_token"`
		} `yaml:"webhook"`
		ErrorAlerting struct {
			Enabled       bool `yaml:"enabled"`
			Threshold     int  `yaml:"threshold"`      // 窗口内 ERROR 数量阈值
			WindowSeconds int  `yaml:"window_seconds"` // 滑动窗口大小（秒）
		} `yaml:"error_alerting"`
	} `yaml:"alerting"`

	// Backup 数据备份配置
	Backup struct {
		Enabled    bool     `yaml:"enabled"`
		OutputDir  string   `yaml:"output_dir"`  // 备份输出目录
		Prefix     string   `yaml:"prefix"`      // 备份文件名前缀
		MaxBackups int      `yaml:"max_backups"` // 最大保留备份数，0=不限制
		Sources    []string `yaml:"sources"`     // 要备份的目录/文件列表
	} `yaml:"backup"`

	// Scheduler 定时任务配置
	Scheduler struct {
		Enabled    bool `yaml:"enabled"`
		MaxHistory int  `yaml:"max_history"` // 执行历史保留条数
	} `yaml:"scheduler"`

	// ICP 备案查询配置
	ICP struct {
		Enabled bool   `yaml:"enabled"`
		APIURL  string `yaml:"api_url"`
		APIKey  string `yaml:"api_key"`
		Timeout int    `yaml:"timeout"`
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

	// 缓存配置
	Cache struct {
		Backend string `yaml:"backend"`
		Redis   struct {
			Addr     string `yaml:"addr"`
			Password string `yaml:"password"`
			DB       int    `yaml:"db"`
			Prefix   string `yaml:"prefix"`
			// 连接池配置
			PoolSize        int `yaml:"pool_size"`          // 连接池大小
			MinIdleConns    int `yaml:"min_idle_conns"`     // 最小空闲连接数
			MaxIdleConns    int `yaml:"max_idle_conns"`     // 最大空闲连接数
			MaxRetries      int `yaml:"max_retries"`        // 最大重试次数
			DialTimeout     int `yaml:"dial_timeout"`       // 连接超时（毫秒）
			ReadTimeout     int `yaml:"read_timeout"`       // 读超时（毫秒）
			WriteTimeout    int `yaml:"write_timeout"`      // 写超时（毫秒）
			PoolTimeout     int `yaml:"pool_timeout"`       // 连接池超时（毫秒）
			ConnMaxLifetime int `yaml:"conn_max_lifetime"`  // 连接最大存活时间（毫秒）
			ConnMaxIdleTime int `yaml:"conn_max_idle_time"` // 连接最大空闲时间（毫秒）
		} `yaml:"redis"`
		// 按引擎的缓存配置
		Engines map[string]EngineCacheConfig `yaml:"engines"`
	} `yaml:"cache"`

	// Persistence controls durable query-result snapshots.
	Persistence struct {
		Enabled       bool   `yaml:"enabled"`
		Directory     string `yaml:"directory"`
		RetentionDays int    `yaml:"retention_days"`
		MaxRecords    int    `yaml:"max_records"`
	} `yaml:"persistence"`
}

// EngineCacheConfig 引擎级别的缓存配置
type EngineCacheConfig struct {
	Enabled bool `yaml:"enabled"`  // 是否启用缓存
	TTL     int  `yaml:"ttl"`      // 缓存时间（秒），0 表示使用全局默认
	MaxSize int  `yaml:"max_size"` // 最大缓存条目数，0 表示使用全局默认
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

// Clone 克隆配置，使用手写深拷贝替代 YAML 序列化方式。
// 优点：更高效，保留 nil vs 空切片区分，不会丢失未导出字段。
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	clone := &Config{}

	// Copy engine configs with Cookie slices
	clone.Engines.Quake = c.Engines.Quake
	clone.Engines.Quake.Cookies = cloneCookies(c.Engines.Quake.Cookies)
	clone.Engines.Zoomeye = c.Engines.Zoomeye
	clone.Engines.Zoomeye.Cookies = cloneCookies(c.Engines.Zoomeye.Cookies)
	clone.Engines.Hunter = c.Engines.Hunter
	clone.Engines.Hunter.Cookies = cloneCookies(c.Engines.Hunter.Cookies)
	clone.Engines.Fofa = c.Engines.Fofa
	clone.Engines.Fofa.Cookies = cloneCookies(c.Engines.Fofa.Cookies)
	clone.Engines.Shodan = c.Engines.Shodan

	// System, Log are all primitives — safe to copy directly
	clone.System = c.System
	clone.Log = c.Log

	// Screenshot (has pointer fields: Fallback, Headless)
	clone.Screenshot = c.Screenshot
	if c.Screenshot.Fallback != nil {
		v := *c.Screenshot.Fallback
		clone.Screenshot.Fallback = &v
	}
	if c.Screenshot.Headless != nil {
		v := *c.Screenshot.Headless
		clone.Screenshot.Headless = &v
	}

	// Web (has slice fields: CORS)
	clone.Web = c.Web
	clone.Web.CORS.AllowedOrigins = cloneStringSlice(c.Web.CORS.AllowedOrigins)
	clone.Web.CORS.AllowedMethods = cloneStringSlice(c.Web.CORS.AllowedMethods)
	clone.Web.CORS.AllowedHeaders = cloneStringSlice(c.Web.CORS.AllowedHeaders)
	clone.Web.CORS.ExposedHeaders = cloneStringSlice(c.Web.CORS.ExposedHeaders)
	clone.Web.Auth = c.Web.Auth

	// Network (has slice: Proxies)
	clone.Network = c.Network
	clone.Network.ProxyPool.Proxies = cloneStringSlice(c.Network.ProxyPool.Proxies)

	// Distributed (has map: NodeAuthTokens)
	clone.Distributed = c.Distributed
	clone.Distributed.NodeAuthTokens = cloneStringMap(c.Distributed.NodeAuthTokens)

	// Scheduler
	clone.Scheduler = c.Scheduler
	clone.ICP = c.ICP
	clone.Alerting = c.Alerting
	clone.Backup = c.Backup
	clone.Backup.Sources = cloneStringSlice(c.Backup.Sources)
	clone.PDTools = c.PDTools
	clone.PDTools.Subfinder.ExtraArgs = cloneStringSlice(c.PDTools.Subfinder.ExtraArgs)
	clone.PDTools.Naabu.ExtraArgs = cloneStringSlice(c.PDTools.Naabu.ExtraArgs)
	clone.PDTools.Httpx.ExtraArgs = cloneStringSlice(c.PDTools.Httpx.ExtraArgs)
	clone.PDTools.Nuclei.ExtraArgs = cloneStringSlice(c.PDTools.Nuclei.ExtraArgs)
	clone.Proxy = c.Proxy
	clone.Persistence = c.Persistence

	// Cache (has map: Engines)
	clone.Cache = c.Cache
	clone.Cache.Engines = cloneEngineCacheMap(c.Cache.Engines)

	return clone
}

func cloneCookies(src []Cookie) []Cookie {
	if src == nil {
		return nil
	}
	out := make([]Cookie, len(src))
	copy(out, src)
	return out
}

func cloneStringSlice(src []string) []string {
	if src == nil {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneEngineCacheMap(src map[string]EngineCacheConfig) map[string]EngineCacheConfig {
	if src == nil {
		return nil
	}
	out := make(map[string]EngineCacheConfig, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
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

// UpdateConfig 原子更新配置
func (m *Manager) UpdateConfig(newConfig *Config) {
	m.config.Store(newConfig)
}

// applyDefaults 方法已移至 defaults.go

// validate 方法已移至 validation.go

// IsValid 检查配置是否有效
func (m *Manager) IsValid() bool {
	return m.config.Load() != nil
}

// GetEngineConfig 获取引擎配置
func (m *Manager) GetEngineConfig(name string) (interface{}, error) {
	cfg := m.config.Load()
	if cfg == nil {
		return nil, fmt.Errorf("config not loaded")
	}

	switch strings.ToLower(name) {
	case "quake":
		return &cfg.Engines.Quake, nil
	case "zoomeye":
		return &cfg.Engines.Zoomeye, nil
	case "hunter":
		return &cfg.Engines.Hunter, nil
	case "fofa":
		return &cfg.Engines.Fofa, nil
	default:
		return nil, fmt.Errorf("unknown engine: %s", name)
	}
}

// Save 保存配置文件
func (m *Manager) Save() error {
	cfg := m.config.Load()
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	dir := filepath.Dir(m.path)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("failed to create directory: %w", err)
		}
	}

	if err := os.WriteFile(m.path, data, 0600); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}
	return os.Chmod(m.path, 0600)
}

// GetEngineCacheConfig 获取引擎级别的缓存配置
func (m *Manager) GetEngineCacheConfig(engineName string) EngineCacheConfig {
	cfg := m.config.Load()
	if cfg == nil {
		return EngineCacheConfig{Enabled: true, TTL: 3600, MaxSize: 500}
	}

	engineName = strings.ToLower(strings.TrimSpace(engineName))
	if engineCfg, exists := cfg.Cache.Engines[engineName]; exists {
		return engineCfg
	}

	return EngineCacheConfig{Enabled: true, TTL: cfg.System.CacheTTL, MaxSize: cfg.System.CacheMaxSize}
}

// GetAllEngineCacheConfigs 获取所有引擎的缓存配置
func (m *Manager) GetAllEngineCacheConfigs() map[string]EngineCacheConfig {
	cfg := m.config.Load()
	if cfg == nil {
		return make(map[string]EngineCacheConfig)
	}
	return cfg.Cache.Engines
}

// IsCacheEnabledForEngine 检查指定引擎是否启用缓存
func (m *Manager) IsCacheEnabledForEngine(engineName string) bool {
	cfg := m.GetEngineCacheConfig(engineName)
	return cfg.Enabled
}

// normalizeProxyList 函数已移至 defaults.go

// GetCacheTTLForEngine 获取指定引擎的缓存 TTL（秒）
func (m *Manager) GetCacheTTLForEngine(engineName string) int {
	cfg := m.GetEngineCacheConfig(engineName)
	if cfg.TTL > 0 {
		return cfg.TTL
	}
	if cfg := m.config.Load(); cfg != nil {
		return cfg.System.CacheTTL
	}
	return 3600
}

// GetCacheMaxSizeForEngine 获取指定引擎的最大缓存条目数
func (m *Manager) GetCacheMaxSizeForEngine(engineName string) int {
	cfg := m.GetEngineCacheConfig(engineName)
	if cfg.MaxSize > 0 {
		return cfg.MaxSize
	}
	if cfg := m.config.Load(); cfg != nil {
		return cfg.System.CacheMaxSize
	}
	return 1000
}

// GetCacheBackend 获取缓存后端类型
func (m *Manager) GetCacheBackend() string {
	cfg := m.config.Load()
	if cfg == nil {
		return "memory"
	}
	backend := strings.ToLower(strings.TrimSpace(cfg.Cache.Backend))
	if backend == "" {
		return "memory"
	}
	return backend
}

// GetRedisAddr 获取Redis地址
func (m *Manager) GetRedisAddr() string {
	cfg := m.config.Load()
	if cfg == nil {
		return "127.0.0.1:6379"
	}
	return strings.TrimSpace(cfg.Cache.Redis.Addr)
}

// GetRedisPassword 获取Redis密码
func (m *Manager) GetRedisPassword() string {
	cfg := m.config.Load()
	if cfg == nil {
		return ""
	}
	return cfg.Cache.Redis.Password
}

// GetRedisDB 获取Redis数据库
func (m *Manager) GetRedisDB() int {
	cfg := m.config.Load()
	if cfg == nil {
		return 0
	}
	return cfg.Cache.Redis.DB
}

// GetRedisPrefix 获取Redis键前缀
func (m *Manager) GetRedisPrefix() string {
	cfg := m.config.Load()
	if cfg == nil {
		return "unimap:"
	}
	prefix := strings.TrimSpace(cfg.Cache.Redis.Prefix)
	if prefix == "" {
		return "unimap:"
	}
	return prefix
}

// generateSecureToken generates a cryptographically secure random token
// of the specified length using URL-safe base64 encoding.
func generateSecureToken(length int) string {
	const charset = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	token := make([]byte, length)
	for i := range token {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			// Fall back to a simple hex token if crypto/rand fails (extremely unlikely)
			b := make([]byte, length/2)
			if _, err := rand.Read(b); err == nil {
				return fmt.Sprintf("%x", b)
			}
			return "fallback-token-" + fmt.Sprintf("%d", os.Getpid())
		}
		token[i] = charset[n.Int64()]
	}
	return string(token)
}

// HashPassword hashes a password using bcrypt with default cost.
func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// CheckPassword compares a password against a bcrypt hash.
func CheckPassword(password, hash string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// saveTokenToConfig 将生成的 token 写入配置文件
func (m *Manager) saveTokenToConfig(config *Config) error {
	if m.path == "" {
		return fmt.Errorf("config path is empty")
	}

	configMap := make(map[string]interface{})
	configMap["web"] = map[string]interface{}{
		"auth": map[string]interface{}{
			"admin_token": config.Web.Auth.AdminToken,
			"enabled":     config.Web.Auth.Enabled,
		},
	}

	data, err := yaml.Marshal(configMap)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// 追加到配置文件
	f, err := os.OpenFile(m.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("failed to open config file: %w", err)
	}
	defer f.Close()

	if _, err := f.WriteString("\n# Auto-generated admin token\n"); err != nil {
		return fmt.Errorf("failed to write token comment: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("failed to write token: %w", err)
	}

	return nil
}
