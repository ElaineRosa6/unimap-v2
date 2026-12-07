// Package runtime assembles the application-level dependencies shared by the
// HTTP server, CLI, and Skill transports.
package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/browser"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/credpool"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	"github.com/ElaineRosa6/unimap-v2/internal/evidence"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/github"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
)

// BuildEngineRegistry constructs enabled engine adapters using the same
// authentication and proxy rules for every application surface.
func BuildEngineRegistry(cfg *config.Config) *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	if cfg == nil {
		return registry
	}

	baseURLs := ConfiguredBaseURLs(cfg)
	records := ConfiguredCredentialRecords(cfg)
	engineOptions := ConfiguredEngineHTTPOptions(cfg)
	engineQPS := ConfiguredEngineQPS(cfg)
	credPool := credPoolOptions{
		maxAttempts: ConfiguredCredPoolMaxAttempts(cfg),
		memory:      ConfiguredCredPoolMemoryOptions(cfg),
	}
	for _, name := range registeredEngineNames {
		if !EngineEnabled(cfg, name) {
			continue
		}
		registry.Register(name, buildEngineAdapter(name, records[name], baseURLs, engineOptions[name], engineQPS[name], credPool))
	}

	if proxyURL := ConfiguredProxyURL(cfg); proxyURL != "" {
		registry.SetProxyAll(proxyURL)
	}
	// system.user_agent 与 system.retry_attempts 逐适配器生效，所以在注册之后
	// 下发一次。凭据池后来重建适配器时会丢掉这一层，credentials.Manager 那边
	// 用同一份 ConfiguredHTTPOptions 补上。
	registry.SetHTTPOptions(ConfiguredHTTPOptions(cfg))
	return registry
}

// ConfiguredHTTPOptions 返回 system.* 里属于引擎 HTTP 客户端的选项。它被两个
// 装配点共用：引擎注册表（首次注册时）与凭据管理器（重建池成员时），这样
// "重建过的引擎悄悄换回默认 UA" 不会发生。
//
// 每台引擎自己的超时不在这里：它是每引擎一个值，见 ConfiguredEngineHTTPOptions。
func ConfiguredHTTPOptions(cfg *config.Config) engine.HTTPOptions {
	if cfg == nil {
		return engine.HTTPOptions{UserAgent: engine.DefaultUserAgent}
	}
	return engine.HTTPOptions{
		UserAgent:     cfg.System.UserAgent,
		RetryAttempts: cfg.System.RetryAttempts,
		// 退避没配时不填，让 engine 包用自己的默认值：这里填 0 会和"配了 0 毫秒"
		// 混同，而后者按约定也是"用默认值"。
		RetryWaitTime:    time.Duration(cfg.System.RetryWaitMS) * time.Millisecond,
		RetryMaxWaitTime: time.Duration(cfg.System.RetryMaxWaitMS) * time.Millisecond,
	}
}

// ConfiguredEngineHTTPOptions 返回每台引擎自己的 HTTP 选项（当前只有 timeout）。
//
// 它和 ConfiguredHTTPOptions 分开，是因为两者作用域不同：UA 与重试次数是全进程
// 一份，可以随时下发给所有已注册的适配器；超时是每引擎一个值，必须在适配器构造
// 时按引擎名带上，否则凭据池重建成员时会换回适配器内置的 30 秒。
//
// GitHub 不在这张表里：它不是引擎适配器，客户端超时在 BuildGitHubClient 里装配。
func ConfiguredEngineHTTPOptions(cfg *config.Config) map[string]engine.HTTPOptions {
	options := make(map[string]engine.HTTPOptions, len(registeredEngineNames))
	if cfg == nil {
		return options
	}
	// 零值与缺失一样表示"保留适配器内置的默认超时"，所以这里不填这一项——
	// 下游按 name 取不到就用零值 HTTPOptions，语义一致。
	timeouts := map[string]int{
		"fofa":      cfg.Engines.Fofa.Timeout,
		"hunter":    cfg.Engines.Hunter.Timeout,
		"quake":     cfg.Engines.Quake.Timeout,
		"zoomeye":   cfg.Engines.Zoomeye.Timeout,
		"shodan":    cfg.Engines.Shodan.Timeout,
		"censys":    cfg.Censys.Timeout,
		"daydaymap": cfg.DayDayMap.Timeout,
	}
	for name, seconds := range timeouts {
		if seconds <= 0 {
			continue
		}
		options[name] = engine.HTTPOptions{Timeout: time.Duration(seconds) * time.Second}
	}
	return options
}

// ConfiguredEngineQPS 返回每台引擎发往上游的每秒请求上限。
//
// 取不到或 <=0 的引擎不限速。默认值由 config 层填好（每台引擎一个保守值），
// 所以"不限速"只可能来自显式配置，不会是忘记配。
func ConfiguredEngineQPS(cfg *config.Config) map[string]int {
	qps := make(map[string]int, len(registeredEngineNames))
	if cfg == nil {
		return qps
	}
	qps["fofa"] = cfg.Engines.Fofa.QPS
	qps["hunter"] = cfg.Engines.Hunter.QPS
	qps["quake"] = cfg.Engines.Quake.QPS
	qps["zoomeye"] = cfg.Engines.Zoomeye.QPS
	qps["shodan"] = cfg.Engines.Shodan.QPS
	qps["censys"] = cfg.Censys.QPS
	qps["daydaymap"] = cfg.DayDayMap.QPS
	return qps
}

// ConfiguredCredPoolMaxAttempts 返回一次逻辑操作最多尝试多少把凭据，对应
// system.credential_pool.max_attempts。它是进程级的一份，引擎池与风鸟共用。
func ConfiguredCredPoolMaxAttempts(cfg *config.Config) int {
	if cfg == nil || cfg.System.CredentialPool.MaxAttempts <= 0 {
		return credpool.DefaultMaxAttempts
	}
	return cfg.System.CredentialPool.MaxAttempts
}

// ConfiguredCredPoolMemoryOptions 返回三种失败各自的冷却时长，对应
// system.credential_pool 的三个 cooldown 字段。零值与缺失一样表示用内置默认值，
// 所以这里只填大于 0 的那些，其余留给 credpool 归一化。
func ConfiguredCredPoolMemoryOptions(cfg *config.Config) pool.MemoryOptions {
	options := pool.MemoryOptions{}
	if cfg == nil {
		return options
	}
	if seconds := cfg.System.CredentialPool.RateLimitCooldownSeconds; seconds > 0 {
		options.Cooldown = time.Duration(seconds) * time.Second
	}
	if seconds := cfg.System.CredentialPool.InvalidCooldownSeconds; seconds > 0 {
		options.InvalidCooldown = time.Duration(seconds) * time.Second
	}
	if seconds := cfg.System.CredentialPool.QuotaCooldownSeconds; seconds > 0 {
		options.QuotaCooldown = time.Duration(seconds) * time.Second
	}
	return options
}

// ApplySystemOptions 把 system.* 里属于查询服务的旋钮装上。引擎侧的 HTTP 旋钮
// 不在这里：它们由 BuildEngineRegistry 与凭据管理器分别下发；异步任务的两个
// 旋钮也不在这里，它们的拥有方是 v2 的 Handler，见 ConfiguredAsyncQueryMaxTasks
// 与 ConfiguredAsyncQueryTimeout。
func ApplySystemOptions(cfg *config.Config, svc *service.V2QueryService) {
	if svc == nil {
		return
	}
	if cfg == nil {
		svc.SetMaxConcurrent(config.DefaultMaxConcurrentEngineQueries)
		return
	}
	svc.SetMaxConcurrent(cfg.System.MaxConcurrent)
	svc.SetModeTimeouts(ConfiguredModeTimeouts(cfg))
	svc.SetPDToolsEnrichMaxTargets(cfg.System.PDToolsEnrichMaxTargets)
	// 缓存的两个旋钮是配套的：只调 TTL 不调容量，内存占用就不受控。零值与缺失
	// 一样表示用内置默认值，由 setter 归一。
	svc.SetCacheTTL(time.Duration(cfg.System.QueryCache.TTLSeconds) * time.Second)
	svc.SetCacheMaxEntries(cfg.System.QueryCache.MaxEntries)
	svc.SetVerifierOptions(ConfiguredVerifierOptions(cfg))
}

// ConfiguredVerifierOptions 返回 active/aggressive 模式端口验证的探测参数，对应
// 配置里的 verifier 段。零值字段不进 Options：验证器对零值的解释是"用内置默认值"，
// 与配置层 0 表示用默认值是同一条规则。
func ConfiguredVerifierOptions(cfg *config.Config) verifier.Options {
	if cfg == nil {
		return verifier.Options{}
	}
	return verifier.Options{
		ConnectTimeout: time.Duration(cfg.Verifier.ConnectTimeoutSeconds) * time.Second,
		ReadTimeout:    time.Duration(cfg.Verifier.ReadTimeoutSeconds) * time.Second,
		Concurrency:    cfg.Verifier.Concurrency,
		RateLimit:      time.Duration(cfg.Verifier.RateLimitMS) * time.Millisecond,
	}
}

// BuildReachabilityProber 建域名可达性探测器，把 reachability 段的三个旋钮装上。
// 它与查询服务、引擎注册表一样是进程级一份：Skill 与 HTTP 接口共用同一个探测器，
// 两处的算力边界因此永远一致。
func BuildReachabilityProber(cfg *config.Config) *reachability.Prober {
	if cfg == nil {
		return reachability.NewProber()
	}
	return reachability.NewProber(
		reachability.WithTimeout(time.Duration(cfg.Reachability.TimeoutSeconds)*time.Second),
		reachability.WithConcurrency(cfg.Reachability.Concurrency),
		reachability.WithMaxDomains(cfg.Reachability.MaxDomains),
	)
}

// ConfiguredAsyncQueryMaxTasks 返回异步任务同时保留的上限，对应
// system.async_query.max_tasks。
func ConfiguredAsyncQueryMaxTasks(cfg *config.Config) int {
	if cfg == nil || cfg.System.AsyncQuery.MaxTasks <= 0 {
		return service.DefaultAsyncQueryMaxTasks
	}
	return cfg.System.AsyncQuery.MaxTasks
}

// ConfiguredAsyncQueryTimeout 返回调用方没给超时时，单个异步任务的默认截止时间，
// 对应 system.async_query.timeout_seconds。
func ConfiguredAsyncQueryTimeout(cfg *config.Config) time.Duration {
	if cfg == nil || cfg.System.AsyncQuery.TimeoutSeconds <= 0 {
		return service.DefaultAsyncQueryTimeout
	}
	return time.Duration(cfg.System.AsyncQuery.TimeoutSeconds) * time.Second
}

// ConfiguredModeTimeouts 把 system.mode_timeouts 翻成执行器认识的形状：秒变成
// Duration，没配的那几种模式不进表——执行器对缺失的一项用内置默认值，所以
// "只调 aggressive"不会顺带把另外三种也改成 0。
func ConfiguredModeTimeouts(cfg *config.Config) map[executor.QueryMode]time.Duration {
	timeouts := make(map[executor.QueryMode]time.Duration, 4)
	if cfg == nil {
		return timeouts
	}
	for mode, seconds := range map[executor.QueryMode]int{
		executor.ModePassive:    cfg.System.ModeTimeouts.Passive,
		executor.ModeActive:     cfg.System.ModeTimeouts.Active,
		executor.ModeAggressive: cfg.System.ModeTimeouts.Aggressive,
		executor.ModeStealth:    cfg.System.ModeTimeouts.Stealth,
	} {
		if seconds <= 0 {
			continue
		}
		timeouts[mode] = time.Duration(seconds) * time.Second
	}
	return timeouts
}

// ConfiguredProxyURL returns the configured global proxy, if enabled.
func ConfiguredProxyURL(cfg *config.Config) string {
	if cfg == nil || !cfg.Proxy.Enabled {
		return ""
	}
	if cfg.Proxy.HTTP != "" {
		return cfg.Proxy.HTTP
	}
	return cfg.Proxy.SOCKS5
}

// ConfiguredBaseURLs returns the configured endpoint roots for credential
// restoration and future adapter factories. Empty values are retained so the
// caller can distinguish an omitted value from a different engine name.
func ConfiguredBaseURLs(cfg *config.Config) map[string]string {
	baseURLs := make(map[string]string)
	if cfg == nil {
		return baseURLs
	}
	baseURLs["fofa"] = cfg.Engines.Fofa.BaseURL
	baseURLs["hunter"] = cfg.Engines.Hunter.BaseURL
	baseURLs["quake"] = cfg.Engines.Quake.BaseURL
	baseURLs["zoomeye"] = cfg.Engines.Zoomeye.BaseURL
	baseURLs["shodan"] = cfg.Engines.Shodan.BaseURL
	baseURLs["censys"] = cfg.Censys.BaseURL
	baseURLs["daydaymap"] = cfg.DayDayMap.BaseURL
	baseURLs["github"] = cfg.GitHub.BaseURL
	return baseURLs
}

// EngineNames 是装配顺序。写死顺序而不是遍历 map，是为了让注册表、日志和测试
// 看到的引擎次序每次都一样。
var EngineNames = []string{"fofa", "hunter", "quake", "zoomeye", "shodan"}

// LightweightEngineNames 是后加的两个轻量空间引擎。它们同样返回资产结果集，
// 所以和五台引擎一起进注册表，凭据池、配额与自检因此不必为它们写特例；只是
// 装配顺序排在五台之后。
var LightweightEngineNames = []string{"censys", "daydaymap"}

// registeredEngineNames 是进引擎注册表的完整顺序：五台空间引擎 + 两个轻量空间
// 引擎。GitHub 不在这里——它是搜索 API，回答的是代码/提交这种线索，不是资产
// 结果集，装的是搜索客户端与专用工具（见 BuildGitHubClient）。
var registeredEngineNames = append(append([]string(nil), EngineNames...), LightweightEngineNames...)

// EngineEnabled 报告配置里这台引擎是否启用。Censys/DayDayMap/GitHub 是后加的
// 轻量集成，凭据解析与开关语义和五台空间引擎一致，所以共用这一处映射；风鸟有
// 自己的配置段与客户端，不在这里。
func EngineEnabled(cfg *config.Config, name string) bool {
	if cfg == nil {
		return false
	}
	switch name {
	case "fofa":
		return cfg.Engines.Fofa.Enabled
	case "hunter":
		return cfg.Engines.Hunter.Enabled
	case "quake":
		return cfg.Engines.Quake.Enabled
	case "zoomeye":
		return cfg.Engines.Zoomeye.Enabled
	case "shodan":
		return cfg.Engines.Shodan.Enabled
	case "censys":
		return cfg.Censys.Enabled
	case "daydaymap":
		return cfg.DayDayMap.Enabled
	case "github":
		return cfg.GitHub.Enabled
	default:
		return false
	}
}

// ConfiguredCredentialRecords 把配置文件里的凭据整理成每引擎的有序槽位列表：
// legacy 槽位（api_key）排在最前，后面依次是 credentials 列表。runtime 与
// credentials.Manager 都用这份结果，配置文件因此只有一种解释。
func ConfiguredCredentialRecords(cfg *config.Config) map[string][]credentials.Record {
	records := make(map[string][]credentials.Record, len(EngineNames))
	if cfg == nil {
		return records
	}
	// 槽位解析只有一处（config.ResolveSlots）：api_key 单值是语法糖，等价于
	// credentials 里的第一项；顺序、id 生成、空槽位丢弃全项目一致。
	records["fofa"] = credentialRecords("fofa", cfg.Engines.Fofa.APIKey, cfg.Engines.Fofa.Email, cfg.Engines.Fofa.QuotaGroup, cfg.Engines.Fofa.Credentials)
	records["hunter"] = credentialRecords("hunter", cfg.Engines.Hunter.APIKey, "", cfg.Engines.Hunter.QuotaGroup, cfg.Engines.Hunter.Credentials)
	records["quake"] = credentialRecords("quake", cfg.Engines.Quake.APIKey, "", cfg.Engines.Quake.QuotaGroup, cfg.Engines.Quake.Credentials)
	records["zoomeye"] = credentialRecords("zoomeye", cfg.Engines.Zoomeye.APIKey, "", cfg.Engines.Zoomeye.QuotaGroup, cfg.Engines.Zoomeye.Credentials)
	records["shodan"] = credentialRecords("shodan", cfg.Engines.Shodan.APIKey, "", cfg.Engines.Shodan.QuotaGroup, cfg.Engines.Shodan.Credentials)
	records["censys"] = credentialRecords("censys", cfg.Censys.APIKey, "", cfg.Censys.QuotaGroup, cfg.Censys.Credentials)
	records["daydaymap"] = credentialRecords("daydaymap", cfg.DayDayMap.APIKey, "", cfg.DayDayMap.QuotaGroup, cfg.DayDayMap.Credentials)
	records["github"] = credentialRecords("github", cfg.GitHub.APIKey, "", cfg.GitHub.QuotaGroup, cfg.GitHub.Credentials)
	return records
}

// credentialRecords 把一份配置槽位整理成凭据层的记录（当前只有 API Key 一种通道）。
func credentialRecords(integration, apiKey, email, quotaGroup string, listed []config.Credential) []credentials.Record {
	slots := config.ResolveSlots(integration, apiKey, email, quotaGroup, listed)
	records := make([]credentials.Record, 0, len(slots))
	for _, slot := range slots {
		records = append(records, credentials.Record{
			ID:         slot.ID,
			Engine:     integration,
			Method:     "api_key",
			APIKey:     strings.TrimSpace(slot.APIKey),
			Email:      strings.TrimSpace(slot.Email),
			Account:    strings.TrimSpace(slot.Account),
			QuotaGroup: strings.TrimSpace(slot.QuotaGroup),
		})
	}
	return records
}

// credPoolOptions 是凭据池的进程级旋钮：一次逻辑操作最多试多少把，以及三种失败
// 各自冷却多久。它由 system.credential_pool 来，引擎池与风鸟共用同一份。
type credPoolOptions struct {
	maxAttempts int
	memory      pool.MemoryOptions
}

// buildEngineAdapter 把配置里的槽位装成一台引擎。有可用凭据时注册的是池子；
// 一个都没有时注册未认证的普通适配器——引擎仍然"在列表里"，只是没认证，
// 这和"这台引擎不存在"是两件事。
//
// httpOpts 与 qps 是这一台引擎自己的选项：前者在构造每个成员适配器时生效，
// 后者由池子在每次查询前执行。credPool 是进程级的凭据轮换策略，所有引擎同一份。
//
// 冷却记忆在这里按引擎新建一份：池子重建（凭据热更新）时要接着用同一个记忆，
// 否则"哪把 Key 刚被上游拒绝"会随配置更换一起忘掉。凭据管理器会从已注册的池上
// 取走这份记忆，见 credentials.Manager.memoryFor。
func buildEngineAdapter(name string, records []credentials.Record, baseURLs map[string]string, httpOpts engine.HTTPOptions, qps int, credPool credPoolOptions) engine.EngineAdapter {
	members := make([]pool.Member, 0, len(records))
	for _, record := range records {
		if strings.TrimSpace(record.APIKey) == "" {
			continue
		}
		adapter, err := credentials.BuildAdapter(record, baseURLs, httpOpts)
		if err != nil {
			// 配置校验已经拦下未知引擎与空槽位；能走到这里说明配置与适配器
			// 实现不同步，退回未认证适配器比让整个进程起不来更合适。
			continue
		}
		members = append(members, pool.Member{ID: record.ID, Adapter: adapter, QuotaGroup: record.QuotaGroup})
	}
	if len(members) == 0 {
		return credentials.EmptyAdapter(name, baseURLs, httpOpts)
	}
	pooled, err := pool.New(name, members, pool.Options{
		QPS:         qps,
		MaxAttempts: credPool.maxAttempts,
		Memory:      pool.NewMemory(credPool.memory),
	})
	if err != nil {
		return credentials.EmptyAdapter(name, baseURLs, httpOpts)
	}
	return pooled
}

// BuildBrowserCapturer 把配置里的浏览器抓取参数变成抓取器。配置不全时不报错，
// 而是返回一个 Status 说明原因、Capture 一律拒绝的抓取器：可选能力没配好不该
// 让进程起不来。
func BuildBrowserCapturer(cfg *config.Config) *browser.Capturer {
	if cfg == nil {
		return browser.NewCapturer(browser.Config{})
	}
	return browser.NewCapturer(browser.Config{
		Enabled:           cfg.Browser.Enabled,
		ChromePath:        cfg.Browser.ChromePath,
		ProfileDir:        cfg.Browser.ProfileDir,
		VirtualTimeBudget: time.Duration(cfg.Browser.VirtualTimeBudgetMS) * time.Millisecond,
		Timeout:           time.Duration(cfg.Browser.Timeout) * time.Second,
		MaxOutputBytes:    cfg.Browser.MaxOutputBytes,
	})
}

// BuildPDToolsManager 用配置装配 ProjectDiscovery 工具管理器。没配置的工具保持
// 关闭：健康检查与自检会如实报 disabled，而不是假装它在。
//
// 八个工具逐个装配，不筛选用得上的那几个：管理器与安装检测本来就支持全部八个，
// 少装一个的后果是那一个在配置面上永远开不了——写进去也不生效，比没有这个旋钮
// 更难发现。
func BuildPDToolsManager(cfg *config.Config) *pdtools.Manager {
	if cfg == nil {
		return pdtools.NewManager(pdtools.ToolsConfig{})
	}
	tool := func(c config.PDToolConfig) pdtools.ToolConfig {
		return pdtools.ToolConfig{Enabled: c.Enabled, BinaryPath: c.BinaryPath, ExtraArgs: c.ExtraArgs, Timeout: c.Timeout}
	}
	nucleiCfg := tool(cfg.PDTools.Nuclei.PDToolConfig)
	nucleiCfg.TemplatesDir = cfg.PDTools.Nuclei.TemplatesDir
	return pdtools.NewManager(pdtools.ToolsConfig{
		DetectTimeoutMS: cfg.PDTools.DetectTimeoutMS,
		MaxOutputBytes:  cfg.PDTools.MaxOutputBytes,
		Subfinder:       tool(cfg.PDTools.Subfinder),
		Naabu:           tool(cfg.PDTools.Naabu),
		Httpx:           tool(cfg.PDTools.Httpx),
		Nuclei:          nucleiCfg,
		Dnsx:            tool(cfg.PDTools.Dnsx),
		Tlsx:            tool(cfg.PDTools.Tlsx),
		Mapcidr:         tool(cfg.PDTools.Mapcidr),
		Cdncheck:        tool(cfg.PDTools.Cdncheck),
	})
}

// BuildICPClient 用配置装配 ICP 备案查询客户端。没配置时它的 Status() 是
// disabled，技能注册点据此跳过注册——工具列表里不该出现一个必然报错的名字。
func BuildICPClient(cfg *config.Config) *icp.Client {
	if cfg == nil {
		return icp.NewClient(icp.Config{})
	}
	return icp.NewClient(icp.Config{
		Enabled:       cfg.ICP.Enabled,
		BaseURL:       cfg.ICP.BaseURL,
		APIKey:        cfg.ICP.APIKey,
		Timeout:       cfg.ICP.Timeout,
		DefaultType:   cfg.ICP.DefaultType,
		MaxConcurrent: cfg.ICP.MaxConcurrent,
		MinIntervalMS: cfg.ICP.MinIntervalMS,
		MaxPerMinute:  cfg.ICP.MaxPerMinute,
		MaxBackoffMS:  cfg.ICP.MaxBackoffMS,
	})
}

// ConfiguredFengniaoKeys 把配置里的风鸟凭据整理成有序槽位：api_key 在前，
// credentials 依次在后——与空间搜索引擎同一套顺序解释，配置文件只有一种读法。
// 空槽位在这里就被丢掉：留一个空 api_key 再靠 credentials 提供凭据是允许的写法。
func ConfiguredFengniaoKeys(cfg *config.Config) []fengniao.Key {
	if cfg == nil {
		return nil
	}
	// 与空间搜索引擎同一处解析（config.ResolveSlots），只是槽位的用途不同。
	slots := config.ResolveSlots("fengniao", cfg.Fengniao.APIKey, "", "", cfg.Fengniao.Credentials)
	keys := make([]fengniao.Key, 0, len(slots))
	for _, slot := range slots {
		keys = append(keys, fengniao.Key{
			ID:      slot.ID,
			APIKey:  strings.TrimSpace(slot.APIKey),
			Account: strings.TrimSpace(slot.Account),
		})
	}
	return keys
}

// BuildFengniaoClient 用配置装配风鸟企业查询客户端。没配置时返回的客户端
// IsEnabled() 为 false，调用方据此跳过工具注册并返回 503，而不是注册一个
// 必然报错的假选项。
//
// 凭据记忆（哪把 Key 刚被拒绝过）在客户端内部按进程存活：本函数目前只在启动时
// 被调用一次，所以"跨版本共享"这件事还没有第二个版本要共享。将来做配置热更新
// 时，把旧客户端的记忆传进 Config.Memory 即可，语义已经就位。
//
// 冷却时长与尝试预算来自 system.credential_pool，与空间搜索引擎的凭据池同一份：
// 两处轮换语义本来就共用 credpool，配置面不该有两个说法。
func BuildFengniaoClient(cfg *config.Config) *fengniao.Client {
	if cfg == nil {
		return fengniao.NewClient(fengniao.Config{})
	}
	return fengniao.NewClient(fengniao.Config{
		Enabled:     cfg.Fengniao.Enabled,
		BaseURL:     cfg.Fengniao.BaseURL,
		Keys:        ConfiguredFengniaoKeys(cfg),
		Timeout:     time.Duration(cfg.Fengniao.Timeout) * time.Second,
		MaxAttempts: ConfiguredCredPoolMaxAttempts(cfg),
		Memory:      credpool.NewMemory(ConfiguredCredPoolMemoryOptions(cfg)),
	})
}

// BuildGitHubClient 用配置装配 GitHub 搜索客户端。槽位解析与空间搜索引擎共用
// config.ResolveSlots：api_key 单值等价于 credentials 里的第一项，顺序与 id 只有
// 一种解释。
//
// 有凭据时按 Bearer 调用，没有凭据时按匿名调用：五条通道里有四条匿名可用（只
// 看得见公开资源），所以"没有凭据"不等于"这个工具没用"，只有代码搜索会明确返回
// auth_required。Account 是判断"换一把 token 有没有意义"的依据——GitHub 的配额
// 按账号算，同账号的第二把 token 不增配额；没写 account 时退回 quota_group，
// 两个都空就按"不知道"处理，不做无谓轮换。
func BuildGitHubClient(cfg *config.Config) *github.Client {
	if cfg == nil {
		return github.NewClient(github.Config{}, nil)
	}
	records := ConfiguredCredentialRecords(cfg)["github"]
	tokens := make([]github.Token, 0, len(records))
	for _, record := range records {
		account := strings.TrimSpace(record.Account)
		if account == "" {
			account = strings.TrimSpace(record.QuotaGroup)
		}
		tokens = append(tokens, github.Token{
			ID:      record.ID,
			Value:   strings.TrimSpace(record.APIKey),
			Account: account,
		})
	}
	return github.NewClient(github.Config{
		Enabled:     cfg.GitHub.Enabled,
		BaseURL:     cfg.GitHub.BaseURL,
		UserAgent:   cfg.System.UserAgent,
		Timeout:     time.Duration(cfg.GitHub.Timeout) * time.Second,
		MaxAttempts: ConfiguredCredPoolMaxAttempts(cfg),
	}, tokens)
}

// Components 汇总可选组件（ICP、企业查询、PDTools）的本地健康快照。
//
// 入参都允许为 nil：nil 意味着组件没有装配，Status 会如实报 disabled 或 error，
// 而不是把"对象非空"当成"可用"。这里不做任何网络调用，也不执行外部工具——
// 健康检查必须便宜且不消耗付费额度，所以配好但没探测过的组件是 unverified。
func Components(icpClient *icp.Client, fengniaoClient *fengniao.Client, pdTools *pdtools.Manager) map[string]health.Component {
	return map[string]health.Component{
		"icp":      icpClient.Status(),
		"fengniao": fengniaoClient.Status(),
		"pdtools":  pdTools.Status(),
	}
}

// BuildEvidenceStore 建线索库：回填的线索落在持久化目录的 evidence 子目录下，
// 与查询结果快照共用同一个 persistence 段的保留口径。
//
// 没有持久化目录时返回 nil（而不是落到进程当前目录）：线索库写到哪里必须是配置说
// 了算，猜一个位置只会让使用者在别处发现一个意外的文件。
func BuildEvidenceStore(cfg *config.Config) *evidence.Store {
	if cfg == nil || strings.TrimSpace(cfg.Persistence.Directory) == "" {
		return nil
	}
	return evidence.NewStore(
		filepath.Join(cfg.Persistence.Directory, "evidence"),
		cfg.Persistence.RetentionDays,
		cfg.Persistence.MaxRecords,
		evidence.WithMaxEntriesPerCall(cfg.Evidence.MaxEntriesPerCall),
	)
}

// BuildSkillRegistry wires the Skill transport to the same service facade,
// engine registry and optional upstream clients used by the HTTP API and CLI.
//
// selfCheck 为 nil 时不注册 self_check 工具：没有事实来源的自检只会返回一个
// 必然报错的假选项。evidenceStore 同理：没有落盘位置，回填工具只会返回一个
// 必然报错的假选项——所以这个参数收具体类型 *evidence.Store，收接口的话
// BuildEvidenceStore 返回的 nil 指针会被包成"非 nil 接口"，判断就失效了。
// prober 为 nil 时按内置默认参数建一个——可达性没有开关，永远可用。
func BuildSkillRegistry(queryService *service.V2QueryService, registry *engine.EngineRegistry, icpClient *icp.Client, fengniaoClient *fengniao.Client, githubClient *github.Client, capturer *browser.Capturer, selfCheck *SelfCheckInputs, evidenceStore *evidence.Store, reconService *recon.Service, prober *reachability.Prober) *skill.SkillRegistry {
	if registry == nil {
		registry = engine.NewEngineRegistry()
	}
	if prober == nil {
		prober = reachability.NewProber()
	}
	skillRegistry := skill.NewSkillRegistry()
	queryAdapter := NewQueryServiceAdapter(queryService)
	quotaAdapter := NewQuotaManagerAdapter(registry)
	engineAdapter := NewEngineRegistryAdapter(registry)
	skillRegistry.Register(skill.NewQuerySkill(queryAdapter, quotaAdapter))
	skillRegistry.Register(skill.NewQuotaSkill(quotaAdapter, engineAdapter))
	skillRegistry.Register(skill.NewEngineSkill(engineAdapter))
	// 可达性探测不依赖凭据也不依赖引擎，所以没有开关：它永远可用。
	skillRegistry.Register(skill.NewReachabilitySkill(prober))
	// dork 语料同理：它只是模板，服务端不发任何搜索请求，执行在调用方那边。
	skillRegistry.Register(skill.NewDorkSkill(nil))
	// 搜索页解析同理：页面是调用方用自己的登录态抓回来的，这里只解析与拼种子，
	// 没有依赖也没有开关。
	skillRegistry.Register(skill.NewCompanySearchSkill())
	if evidenceStore != nil {
		// 回填要落到盘上，所以只在有持久化目录时注册。
		skillRegistry.Register(skill.NewSearchEvidenceSkill(evidenceStore))
	}
	// 与引擎同理：上游没配置就不注册这个工具，注册一个必然报错的工具
	// 只会让使用者在工具列表里看到一个假选项。
	if icpClient != nil && icpClient.IsEnabled() {
		skillRegistry.Register(skill.NewICPSkill(icpClient))
	}
	if fengniaoClient != nil && fengniaoClient.IsEnabled() {
		skillRegistry.Register(skill.NewCompanySkill(fengniaoClient))
	}
	// 爱企查页面抓取要有可用的浏览器 profile 才有意义；没配就注册一个必然报错的
	// 工具，只会让使用者在工具列表里看到一个假选项。
	if capturer != nil && capturer.Status().Available {
		skillRegistry.Register(skill.NewCompanyPageSkill(capturer))
	}
	// GitHub 与 ICP 同理：配置里关掉就不注册。这里不额外要求"有凭据"——五条
	// 通道里四条匿名可用，匿名的结果只覆盖公开资源，但那仍然是真结果。
	if githubClient != nil && githubClient.IsEnabled() {
		skillRegistry.Register(skill.NewSearchGitHubSkill(githubClient))
		skillRegistry.Register(skill.NewGitHubRateLimitSkill(githubClient))
	}
	// 实体扩展与 GitHub 同理：配置里没开、或者两个通道（ICP / 引擎）都没有可用
	// 的那个，就不注册这个工具。Enabled() 是"确实有能查的通道"，不是"对象非空"。
	if reconService != nil && reconService.Enabled() {
		skillRegistry.Register(skill.NewReconSkill(reconService))
	}
	if selfCheck != nil {
		// 自检要报"注册了哪些技能"，所以快照必须在注册完成之后再取：闭包读的是
		// 这个已经注册完毕的注册表，而不是一份启动中途的残缺列表。
		inputs := *selfCheck
		skillRegistry.Register(skill.NewSelfCheckSkill(func(ctx context.Context) selfcheck.Snapshot {
			snapshotInputs := inputs
			snapshotInputs.Skills = skillRegistry.List()
			return BuildSelfCheckSnapshot(ctx, snapshotInputs)
		}))
	}
	return skillRegistry
}

// QueryServiceAdapter adapts the application query facade to the Skill
// interface while preserving the legacy single-query broadcast contract.
type QueryServiceAdapter struct {
	svc *service.V2QueryService
}

func NewQueryServiceAdapter(svc *service.V2QueryService) *QueryServiceAdapter {
	return &QueryServiceAdapter{svc: svc}
}

// ExecuteNativeQuery forwards one execution request to the shared facade
// without rewriting any query values. Processed assets are returned so callers
// receive the reliability, verification and annotations computed server-side.
func (a *QueryServiceAdapter) ExecuteNativeQuery(ctx context.Context, opts skill.QueryOptions) (skill.NativeQueryResult, error) {
	if a.svc == nil {
		return skill.NativeQueryResult{}, fmt.Errorf("query service is not configured")
	}
	resp, err := a.svc.Execute(ctx, service.QueryRequest{
		Queries:        opts.Queries,
		PageSize:       opts.PageSize,
		MaxAssets:      opts.MaxAssets,
		Page:           opts.Page,
		Mode:           executor.QueryMode(opts.Mode),
		VerifyAlive:    opts.VerifyAlive,
		MinReliability: processor.ReliabilityLevel(opts.MinReliability),
	})
	if err != nil {
		return skill.NativeQueryResult{}, err
	}
	sources := make(map[string]executor.EngineResultStats, len(resp.DetailedEngineStats))
	for name, stats := range resp.DetailedEngineStats {
		if stats != nil {
			sources[name] = *stats
		}
	}
	// outcome 原样转发：它是这次运行自己的判定，Skill 层不该重新猜一个。
	return skill.NativeQueryResult{
		Assets:  resp.ProcessedAssets,
		Errors:  resp.Errors,
		Sources: sources,
		Outcome: resp.Outcome,
	}, nil
}

func (a *QueryServiceAdapter) ResolveEngines(engines []string) []string {
	if a.svc == nil {
		return nil
	}
	available := a.svc.GetAvailableEngines()
	if len(engines) == 0 {
		return available
	}
	resolved := make([]string, 0, len(engines))
	for _, name := range engines {
		for _, availableName := range available {
			if name == availableName {
				resolved = append(resolved, name)
			}
		}
	}
	return resolved
}

// QuotaManagerAdapter exposes registry quota operations to Skill tools.
type QuotaManagerAdapter struct {
	registry *engine.EngineRegistry
}

func NewQuotaManagerAdapter(registry *engine.EngineRegistry) *QuotaManagerAdapter {
	return &QuotaManagerAdapter{registry: registry}
}

func (a *QuotaManagerAdapter) CheckQuota(engineName string) (bool, string) {
	adapter, err := a.registry.GetAdapter(engineName)
	if err != nil {
		return false, "engine not found"
	}
	if !adapter.IsAuthenticated() {
		return false, "engine not authenticated"
	}
	return true, ""
}

func (a *QuotaManagerAdapter) ConsumeQuota(string, int) error { return nil }

// GetQuotaStatus 用调用方的 context 查询配额：一次配额查询就是一次网络请求，
// 它必须和请求一起被取消，而不是拿着 Background 在上游超时之后继续跑。
func (a *QuotaManagerAdapter) GetQuotaStatus(ctx context.Context, engineName string) (map[string]interface{}, error) {
	quota, err := a.registry.GetQuotaStatusFor(ctx, engineName)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"engine":          quota.Engine,
		"has_api_key":     quota.HasAPIKey,
		"api_key_balance": quota.APIKeyBalance,
		"balance_known":   quota.BalanceKnown,
		"last_check_time": quota.LastCheckTime,
		"expires_at":      quota.ExpiresAt,
		"error":           quota.Error,
	}, nil
}

// EngineRegistryAdapter exposes the typed adapter contract to Skill tools.
type EngineRegistryAdapter struct {
	registry *engine.EngineRegistry
}

func NewEngineRegistryAdapter(registry *engine.EngineRegistry) *EngineRegistryAdapter {
	return &EngineRegistryAdapter{registry: registry}
}

func (a *EngineRegistryAdapter) ListAdapters() []string {
	if a.registry == nil {
		return nil
	}
	return a.registry.ListAdapters()
}

func (a *EngineRegistryAdapter) GetAdapter(name string) (engine.EngineAdapter, error) {
	if a.registry == nil {
		return nil, fmt.Errorf("engine registry is not configured")
	}
	adapter, err := a.registry.GetAdapter(strings.ToLower(strings.TrimSpace(name)))
	if err != nil {
		return nil, fmt.Errorf("engine %s not found: %w", name, err)
	}
	return adapter, nil
}
