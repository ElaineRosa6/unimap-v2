// Package runtime assembles the application-level dependencies shared by the
// HTTP server, CLI, and Skill transports.
package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/browser"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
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
	for _, name := range EngineNames {
		if !EngineEnabled(cfg, name) {
			continue
		}
		registry.Register(name, buildEngineAdapter(name, records[name], baseURLs))
	}

	if proxyURL := ConfiguredProxyURL(cfg); proxyURL != "" {
		registry.SetProxyAll(proxyURL)
	}
	return registry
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
	return baseURLs
}

// EngineNames 是装配顺序。写死顺序而不是遍历 map，是为了让注册表、日志和测试
// 看到的引擎次序每次都一样。
var EngineNames = []string{"fofa", "hunter", "quake", "zoomeye", "shodan"}

// EngineEnabled 报告配置里这台引擎是否启用。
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
	records["fofa"] = append(
		[]credentials.Record{legacyCredentialRecord("fofa", cfg.Engines.Fofa.APIKey, cfg.Engines.Fofa.Email, cfg.Engines.Fofa.QuotaGroup)},
		listedCredentialRecords("fofa", cfg.Engines.Fofa.Credentials)...,
	)
	records["hunter"] = append(
		[]credentials.Record{legacyCredentialRecord("hunter", cfg.Engines.Hunter.APIKey, "", cfg.Engines.Hunter.QuotaGroup)},
		listedCredentialRecords("hunter", cfg.Engines.Hunter.Credentials)...,
	)
	records["quake"] = append(
		[]credentials.Record{legacyCredentialRecord("quake", cfg.Engines.Quake.APIKey, "", cfg.Engines.Quake.QuotaGroup)},
		listedCredentialRecords("quake", cfg.Engines.Quake.Credentials)...,
	)
	records["zoomeye"] = append(
		[]credentials.Record{legacyCredentialRecord("zoomeye", cfg.Engines.Zoomeye.APIKey, "", cfg.Engines.Zoomeye.QuotaGroup)},
		listedCredentialRecords("zoomeye", cfg.Engines.Zoomeye.Credentials)...,
	)
	records["shodan"] = append(
		[]credentials.Record{legacyCredentialRecord("shodan", cfg.Engines.Shodan.APIKey, "", cfg.Engines.Shodan.QuotaGroup)},
		listedCredentialRecords("shodan", cfg.Engines.Shodan.Credentials)...,
	)
	return records
}

// legacyCredentialRecord 生成 legacy 槽位：它只有 api_key 一种内容。
func legacyCredentialRecord(name, apiKey, email, quotaGroup string) credentials.Record {
	record := credentials.Record{
		ID:         credentials.LegacyCredentialID(name),
		Engine:     name,
		Method:     "api_key",
		APIKey:     strings.TrimSpace(apiKey),
		Email:      strings.TrimSpace(email),
		QuotaGroup: strings.TrimSpace(quotaGroup),
	}
	return record
}

// listedCredentialRecords 生成 credentials 列表对应的槽位。id 留空时按
// "engine#序号" 生成，槽位因此在同一份配置下始终稳定。
func listedCredentialRecords(name string, listed []config.Credential) []credentials.Record {
	records := make([]credentials.Record, 0, len(listed))
	for index, item := range listed {
		record := credentials.Record{
			ID:         credentials.SlotCredentialID(name, index),
			Engine:     name,
			Method:     "api_key",
			APIKey:     strings.TrimSpace(item.APIKey),
			Email:      strings.TrimSpace(item.Email),
			Account:    strings.TrimSpace(item.Account),
			QuotaGroup: strings.TrimSpace(item.QuotaGroup),
		}
		if id := strings.TrimSpace(item.ID); id != "" {
			record.ID = id
		}
		records = append(records, record)
	}
	return records
}

// buildEngineAdapter 把配置里的槽位装成一台引擎。有可用凭据时注册的是池子；
// 一个都没有时注册未认证的普通适配器——引擎仍然"在列表里"，只是没认证，
// 这和"这台引擎不存在"是两件事。
func buildEngineAdapter(name string, records []credentials.Record, baseURLs map[string]string) engine.EngineAdapter {
	members := make([]pool.Member, 0, len(records))
	for _, record := range records {
		if strings.TrimSpace(record.APIKey) == "" {
			continue
		}
		adapter, err := credentials.BuildAdapter(record, baseURLs)
		if err != nil {
			// 配置校验已经拦下未知引擎与空槽位；能走到这里说明配置与适配器
			// 实现不同步，退回未认证适配器比让整个进程起不来更合适。
			continue
		}
		members = append(members, pool.Member{ID: record.ID, Adapter: adapter, QuotaGroup: record.QuotaGroup})
	}
	if len(members) == 0 {
		return credentials.EmptyAdapter(name, baseURLs)
	}
	pooled, err := pool.New(name, members, pool.Options{})
	if err != nil {
		return credentials.EmptyAdapter(name, baseURLs)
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

// ConfiguredFengniaoKeys 把配置里的风鸟凭据整理成有序槽位：api_key 在前，
// credentials 依次在后——与空间搜索引擎同一套顺序解释，配置文件只有一种读法。
// 空槽位在这里就被丢掉：留一个空 api_key 再靠 credentials 提供凭据是允许的写法。
func ConfiguredFengniaoKeys(cfg *config.Config) []fengniao.Key {
	if cfg == nil {
		return nil
	}
	keys := make([]fengniao.Key, 0, len(cfg.Fengniao.Credentials)+1)
	if key := strings.TrimSpace(cfg.Fengniao.APIKey); key != "" {
		keys = append(keys, fengniao.Key{ID: credentials.LegacyCredentialID("fengniao"), APIKey: key})
	}
	for index, credential := range cfg.Fengniao.Credentials {
		if strings.TrimSpace(credential.APIKey) == "" {
			continue
		}
		id := strings.TrimSpace(credential.ID)
		if id == "" {
			id = fmt.Sprintf("fengniao#%d", index)
		}
		keys = append(keys, fengniao.Key{ID: id, APIKey: credential.APIKey, Account: credential.Account})
	}
	return keys
}

// BuildFengniaoClient 用配置装配风鸟企业查询客户端。没配置时返回的客户端
// IsEnabled() 为 false，调用方据此跳过工具注册并返回 503，而不是注册一个
// 必然报错的假选项。
func BuildFengniaoClient(cfg *config.Config) *fengniao.Client {
	if cfg == nil {
		return fengniao.NewClient(fengniao.Config{})
	}
	return fengniao.NewClient(fengniao.Config{
		Enabled: cfg.Fengniao.Enabled,
		BaseURL: cfg.Fengniao.BaseURL,
		Keys:    ConfiguredFengniaoKeys(cfg),
		Timeout: time.Duration(cfg.Fengniao.Timeout) * time.Second,
	})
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

// BuildSkillRegistry wires the Skill transport to the same service facade,
// engine registry and optional upstream clients used by the HTTP API and CLI.
func BuildSkillRegistry(queryService *service.V2QueryService, registry *engine.EngineRegistry, icpClient *icp.Client, fengniaoClient *fengniao.Client, capturer *browser.Capturer) *skill.SkillRegistry {
	if registry == nil {
		registry = engine.NewEngineRegistry()
	}
	skillRegistry := skill.NewSkillRegistry()
	queryAdapter := NewQueryServiceAdapter(queryService)
	quotaAdapter := NewQuotaManagerAdapter(registry)
	engineAdapter := NewEngineRegistryAdapter(registry)
	skillRegistry.Register(skill.NewQuerySkill(queryAdapter, quotaAdapter))
	skillRegistry.Register(skill.NewQuotaSkill(quotaAdapter, engineAdapter))
	skillRegistry.Register(skill.NewEngineSkill(engineAdapter))
	// 可达性探测不依赖凭据也不依赖引擎，所以没有开关：它永远可用。
	skillRegistry.Register(skill.NewReachabilitySkill(reachability.NewProber()))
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
