package config

import (
	"fmt"
	"os"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

// EngineConfig 是单个空间测绘引擎的通用连接与凭据配置。
type EngineConfig struct {
	Enabled     bool         `yaml:"enabled"`
	APIKey      string       `yaml:"api_key"`
	BaseURL     string       `yaml:"base_url"`
	QPS         int          `yaml:"qps"`
	Timeout     int          `yaml:"timeout"`
	QuotaGroup  string       `yaml:"quota_group"`
	Credentials []Credential `yaml:"credentials"`
}

// FofaEngineConfig 在通用引擎配置之上补充官方 API 需要的邮箱字段。
type FofaEngineConfig struct {
	EngineConfig `yaml:",inline"`
	Email        string `yaml:"email"`
}

// PDToolConfig 是单个 ProjectDiscovery CLI 工具的配置。
type PDToolConfig struct {
	Enabled    bool     `yaml:"enabled"`
	BinaryPath string   `yaml:"binary_path"`
	ExtraArgs  []string `yaml:"extra_args"`
	Timeout    int      `yaml:"timeout"`
}

// NucleiToolConfig 在通用工具配置之上补充模板目录配置。
type NucleiToolConfig struct {
	PDToolConfig `yaml:",inline"`
	TemplatesDir string `yaml:"templates_dir"`
}

// Config 系统配置结构
type Config struct {
	Engines struct {
		Quake   EngineConfig     `yaml:"quake"`
		Zoomeye EngineConfig     `yaml:"zoomeye"`
		Hunter  EngineConfig     `yaml:"hunter"`
		Fofa    FofaEngineConfig `yaml:"fofa"`
		Shodan  EngineConfig     `yaml:"shodan"`
	} `yaml:"engines"`

	// Censys 是 Censys Platform API v3，凭据是 censys_ 前缀的 PAT（Bearer 鉴权）。
	// 能力按凭据档位不同：搜索要 Starter 及以上，按 ID 查资产 Free 档就能用。
	Censys EngineConfig `yaml:"censys"`

	// DayDayMap 走纯 API（与浏览器无关）：查询关键词 base64 后提交，凭据走
	// api-key 请求头。
	DayDayMap EngineConfig `yaml:"daydaymap"`

	// GitHub 是 REST API 搜索通道（不是网页抓取）。三条通道鉴权要求不同：
	// 代码搜索必须带凭据，提交/仓库/用户搜索可以匿名。配额按账号算——同一账号
	// 的多把 token 共用一份，所以配多把 Key 不会把限额变大。
	GitHub EngineConfig `yaml:"github"`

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
			MaxBodyBytes int64 `yaml:"max_body_bytes"`
		} `yaml:"request_limits"`
		// Server 是 HTTP 服务器自身的三个超时（秒）。WriteTimeout 必须不小于
		// 最慢工作流模式的整轮预算，否则 aggressive 查询会在响应写完前被截断。
		Server struct {
			ReadHeaderTimeout int `yaml:"read_header_timeout"`
			WriteTimeout      int `yaml:"write_timeout"`
			IdleTimeout       int `yaml:"idle_timeout"`
		} `yaml:"server"`
		Auth struct {
			APIKeyStore       string `yaml:"api_key_store"`       // API Key 文件路径
			CredentialStore   string `yaml:"credential_store"`    // 加密引擎凭据文件
			CredentialKeyFile string `yaml:"credential_key_file"` // 本地 AES-256 密钥文件
		} `yaml:"auth"`
	} `yaml:"web"`

	// MCP 控制 Streamable HTTP 异步工具执行的超时、结果保留期和并发上限，0 用内置默认值。
	MCP struct {
		AsyncTimeoutSeconds int `yaml:"async_timeout_seconds"`
		TaskTTLSeconds      int `yaml:"task_ttl_seconds"`
		MaxTasks            int `yaml:"max_tasks"`
	} `yaml:"mcp"`

	// System 是进程级的行为旋钮。放在这里的三项各自有一个真实读取方：
	// max_concurrent 进执行器的引擎并发上限，retry_attempts 与 user_agent 进
	// 每台引擎的 HTTP 客户端。没有读取方的旋钮不放进来——写了不生效比没有
	// 这个旋钮更糟。
	System struct {
		// MaxConcurrent 是同一时刻在飞的引擎查询数上限（进程内合计）。0 表示
		// 用内置默认值。一次综合查询最多同时问 7 台引擎，所以默认值不掐单次
		// 请求的扇出，它约束的是多个请求同时打上游时的总量。
		MaxConcurrent int `yaml:"max_concurrent"`
		// RetryAttempts 是传输层失败（连不上、TLS 失败、超时）后的重试次数，
		// 0 表示不重试。只重试传输层失败：4xx/5xx、限流、凭据被拒都不重试。
		// 默认不重试，因为上游可能已经为上一次超时的查询计过价，重试一次就是
		// 再花一次额度。
		RetryAttempts int `yaml:"retry_attempts"`
		// RetryWaitMS 与 RetryMaxWaitMS 是重试之间的退避：首次等待与退避上限，
		// 单位毫秒，<=0 用内置默认值（200 / 2000）。它们只在 retry_attempts
		// 大于 0 时才起作用，因为不重试就无所谓等多久。
		//
		// 之所以可调：resty 的退避是间隔翻倍，默认两秒封顶意味着重试三次就要
		// 耗掉约 6 秒。对"连不上就快速失败、让 agent 换一台引擎问"的部署来说
		// 这个节奏太慢，而对高延迟链路上的部署又可能太短。
		RetryWaitMS    int `yaml:"retry_wait_ms"`
		RetryMaxWaitMS int `yaml:"retry_max_wait_ms"`
		// UserAgent 是发往各引擎上游的 User-Agent，用于标明这次调用来自哪个
		// 部署。留空时用内置的 "unimap-v2"。它只用于如实标识自己，不用来伪装
		// 成浏览器，也不用来绕开任何限流。
		UserAgent string `yaml:"user_agent"`
		// ModeTimeouts 是四种工作流模式的整轮超时（秒），零值用内置默认值。
		// aggressive 默认 300 秒：它要跑端口验证、标注与 PDTools，慢一点是正常的。
		ModeTimeouts struct {
			Passive    int `yaml:"passive"`
			Active     int `yaml:"active"`
			Aggressive int `yaml:"aggressive"`
			Stealth    int `yaml:"stealth"`
		} `yaml:"mode_timeouts"`
		// QueryCache 是进程内查询缓存：TTLSeconds 控制一条缓存结果存活多久，
		// MaxEntries 是容量上限（满了整表刷新，不是逐条淘汰）。
		QueryCache struct {
			TTLSeconds int `yaml:"ttl_seconds"`
			MaxEntries int `yaml:"max_entries"`
		} `yaml:"query_cache"`
		// AsyncQuery 是异步查询任务：MaxTasks 是同时保留的任务数，TimeoutSeconds
		// 是调用方没给超时时的单任务默认截止时间。
		AsyncQuery struct {
			MaxTasks       int `yaml:"max_tasks"`
			TimeoutSeconds int `yaml:"timeout_seconds"`
		} `yaml:"async_query"`
		// CredentialPool 是凭据池的轮换策略：一次逻辑操作最多试多少把凭据，
		// 以及三种失败（限流 / 凭据被拒 / 额度耗尽）各自冷却多久（秒）。
		CredentialPool struct {
			MaxAttempts              int `yaml:"max_attempts"`
			RateLimitCooldownSeconds int `yaml:"rate_limit_cooldown_seconds"`
			InvalidCooldownSeconds   int `yaml:"invalid_cooldown_seconds"`
			QuotaCooldownSeconds     int `yaml:"quota_cooldown_seconds"`
		} `yaml:"credential_pool"`
		// PDToolsEnrichMaxTargets 是 aggressive 模式 PDTools 富化最多处理多少个
		// 目标（按相关性排序的前 N 个）。0 用内置默认值。
		PDToolsEnrichMaxTargets int `yaml:"pdtools_enrich_max_targets"`
	} `yaml:"system"`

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
		// MaxPerMinute 是一个滑动窗口（60 秒）内允许发往上游的请求数上限；0 表示
		// 用内置默认值（20）。最小间隔管"两次之间隔多久"，它管"一分钟一共打几次"，
		// 枚举一个主体的备案列表时后者才是真正的约束。
		MaxPerMinute int `yaml:"max_per_minute"`
		// MaxBackoffMS 是被上游限流后退避的天花板（毫秒）；0 表示用内置默认值
		// （30000）。退避从 min_interval_ms 起逐次翻倍，最多到这里，所以它直接
		// 决定"被限流一次之后要慢多久"。比 min_interval_ms 小的值会被抬到后者。
		MaxBackoffMS int `yaml:"max_backoff_ms"`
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

	// ProjectDiscovery 工具配置。每把工具有自己的 enabled / binary_path /
	// extra_args / timeout（一次扫描跑多久）。detect_timeout_ms 是进程级一项，
	// 只管安装检测时等 `-version` 回显多久。
	PDTools struct {
		// DetectTimeoutMS 是安装检测时等 `-version` 回显的毫秒数；0 表示用内置
		// 默认值（5000）。Windows 上首次冷启动可能被杀软实时扫描拦住，起得来但
		// 慢，检测就会误报"没装"——自检结果是使用者判断装没装的依据，所以这个
		// 值得能调。
		DetectTimeoutMS int              `yaml:"detect_timeout_ms"`
		MaxOutputBytes  int              `yaml:"max_output_bytes"`
		Subfinder       PDToolConfig     `yaml:"subfinder"`
		Naabu           PDToolConfig     `yaml:"naabu"`
		Httpx           PDToolConfig     `yaml:"httpx"`
		Nuclei          NucleiToolConfig `yaml:"nuclei"`
		// 下面四个工具与上面四个同一套写法。管理器与安装检测本就支持它们，
		// 缺的只是装配：不配置就是 disabled，自检会如实报出来。
		Dnsx     PDToolConfig `yaml:"dnsx"`
		Tlsx     PDToolConfig `yaml:"tlsx"`
		Mapcidr  PDToolConfig `yaml:"mapcidr"`
		Cdncheck PDToolConfig `yaml:"cdncheck"`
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

	// Verifier 是 active/aggressive 模式端口验证的探测参数（秒 / 毫秒）。
	Verifier struct {
		ConnectTimeoutSeconds int `yaml:"connect_timeout_seconds"`
		ReadTimeoutSeconds    int `yaml:"read_timeout_seconds"`
		Concurrency           int `yaml:"concurrency"`
		RateLimitMS           int `yaml:"rate_limit_ms"`
	} `yaml:"verifier"`

	// Reachability 是域名可达性验证（check_reachability）的探测参数。
	Reachability struct {
		TimeoutSeconds int `yaml:"timeout_seconds"`
		Concurrency    int `yaml:"concurrency"`
		MaxDomains     int `yaml:"max_domains"`
	} `yaml:"reachability"`

	// Logging 是服务进程的日志输出。每个字段没写时回落对应的 LOG_* 环境变量
	// （LOG_LEVEL / LOG_FILE / LOG_ENCODING / LOG_ROTATE / LOG_MAX_SIZE_MB /
	// LOG_MAX_BACKUPS / LOG_MAX_AGE_DAYS / LOG_BUFFER_SIZE），两者都没有按
	// logger 自己的默认值；file 留空时只写标准输出（容器的默认形态）。
	// Compress 与 Async 没有环境变量：配置里 false 与"没写"分不清，给一个只能
	// 打开它们的环境变量会覆盖显式写的 false。Environment 只认 UNIMAP_ENV。
	Logging struct {
		Level      string `yaml:"level"`
		File       string `yaml:"file"`
		Encoding   string `yaml:"encoding"`
		Rotate     *bool  `yaml:"rotate"` // nil = 有 file 时默认轮转
		MaxSizeMB  int    `yaml:"max_size_mb"`
		MaxBackups int    `yaml:"max_backups"`
		MaxAgeDays int    `yaml:"max_age_days"`
		Compress   bool   `yaml:"compress"`
		Async      bool   `yaml:"async"`
		BufferSize int    `yaml:"buffer_size"`
	} `yaml:"logging"`

	// 代理配置
	Proxy struct {
		Enabled bool   `yaml:"enabled"`
		HTTP    string `yaml:"http"`
		SOCKS5  string `yaml:"socks5"`
	} `yaml:"proxy"`

	// Recon 是实体扩展工作流（施工单 W7）的配置：种子 → ICP 备案 → DNS → 测绘
	// 引擎 → 关联推断。零值字段由 recon.DefaultLimits() 补齐，那边的默认值就是
	// 决议 §6 的保守首版试运行配置；这里只写使用者的覆盖项，不重复一套数字。
	Recon struct {
		Enabled bool `yaml:"enabled"`
		// DNSEnabled 控制系统解析器把根域解析成地址，默认开；子域枚举与批量解析
		// 另由 pdtools.subfinder / pdtools.dnsx 的开关决定。
		DNSEnabled bool `yaml:"dns_enabled"`
		// 下面这些上限都只影响单次运行的花费。调大之前先按 §6 用真实分页计量。
		MaxSubjects        int `yaml:"max_subjects"`
		ICPPagesPerSubject int `yaml:"icp_pages_per_subject"`
		ICPPageSize        int `yaml:"icp_page_size"`
		ICPPageSizeMax     int `yaml:"icp_page_size_max"`
		ICPMinIntervalMS   int `yaml:"icp_min_interval_ms"`
		ICPSleepCeilingMS  int `yaml:"icp_sleep_ceiling_ms"`
		// ICPLicenceVariants / ICPLicenceProbes 是备案号服务序号探测的两个上限：
		// 每个基号试几个序号、一次运行总共试几次。
		ICPLicenceVariants int `yaml:"icp_licence_variants"`
		ICPLicenceProbes   int `yaml:"icp_licence_probes"`
		// EnginePageSize 是引擎阶段每台引擎每次取多少条。
		EnginePageSize int `yaml:"engine_page_size"`
		// 翻页深度与扫描轮数是仅有的两个可以在单次运行里往上调的上限，天花板在这里：
		// 默认深度只覆盖上游列表的一小段（实测一个单位名报 1691 条 / 85 页），调深要
		// 显式写运行参数，而且最多到这里。调深不等于调快，节流照旧。
		ICPPagesHardMax  int `yaml:"icp_pages_hard_max"`
		ICPScanRounds    int `yaml:"icp_scan_rounds"`
		ICPScanRoundsMax int `yaml:"icp_scan_rounds_max"`
		// EquityEnabled 控制股权穿透：它要花企业数据通道（风鸟）的额度，所以默认
		// 关闭，而且即使这里打开，还要那个通道本身配好（fengniao.enabled）才会真的
		// 发起查询。关着的时候品牌简称仍然只是提示，不会被解析成企业名。
		EquityEnabled bool `yaml:"equity_enabled"`
		// EquityRounds 是股权穿透往两个方向各走几层，可以往上调，最多到 EquityRoundsMax；
		// MaxEquityCompanies 是一次运行接纳的公司数上限（种子也在内），单次请求夹在这个值上。
		EquityRounds       int `yaml:"equity_rounds"`
		EquityRoundsMax    int `yaml:"equity_rounds_max"`
		MaxEquityCompanies int `yaml:"max_equity_companies"`
		MaxRootDomains     int `yaml:"max_root_domains"`
		MaxCandidates      int `yaml:"max_candidates"`
		MaxAssets          int `yaml:"max_assets"`
		MaxHTTPRequests    int `yaml:"max_http_requests"`
		MaxEngineSearches  int `yaml:"max_engine_searches"`
		MaxDNSLookups      int `yaml:"max_dns_lookups"`
		MaxRecursionRounds int `yaml:"max_recursion_rounds"`
		DeadlineSeconds    int `yaml:"deadline_seconds"`
		// ExternalSources 是可关闭的第三方来源。它们会把种子域名披露给第三方，
		// 所以默认关闭，而且即使这里打开，单次运行还要再显式选择一次。
		ExternalSources struct {
			CrtSh struct {
				Enabled bool   `yaml:"enabled"`
				BaseURL string `yaml:"base_url"`
				// TimeoutSeconds 是单次 crt.sh 查询的超时（秒），0 表示用内置
				// 默认值（30）。crt.sh 是公开接口，高峰期一次查询可能拖很久，
				// 而它只是实体扩展里的一条可选来源：卡在这里会连累整轮运行。
				TimeoutSeconds int `yaml:"timeout_seconds"`
				MaxNames       int `yaml:"max_names"`
			} `yaml:"crt_sh"`
		} `yaml:"external_sources"`
	} `yaml:"recon"`

	// Persistence controls durable query-result snapshots.
	Persistence struct {
		Enabled       bool   `yaml:"enabled"`
		Directory     string `yaml:"directory"`
		RetentionDays int    `yaml:"retention_days"`
		MaxRecords    int    `yaml:"max_records"`
	} `yaml:"persistence"`

	// Evidence 是 record_search_evidence 这条回填通道的旋钮。
	Evidence struct {
		// MaxEntriesPerCall 是单次回填的条数上限，0 表示用内置默认值（1000）。
		// 它是对外契约的一部分：超了整批被拒，而 record_search_evidence 的
		// schema 会按生效值写出这个数，所以 agent 在调用前就知道该分几批交。
		MaxEntriesPerCall int `yaml:"max_entries_per_call"`
	} `yaml:"evidence"`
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
