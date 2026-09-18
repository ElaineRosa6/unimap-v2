// Package runtime assembles the application-level dependencies shared by the
// HTTP server, CLI, and Skill transports.
package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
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

	if cfg.Engines.Fofa.Enabled {
		if len(cfg.Engines.Fofa.Cookies) > 0 && cfg.Engines.Fofa.APIKey == "" {
			registry.Register("fofa", engine.NewFofaAdapterWithCookie(ToEngineCookies(cfg.Engines.Fofa.Cookies)))
		} else {
			registry.Register("fofa", engine.NewFofaAdapterWithBaseURL(
				cfg.Engines.Fofa.APIKey,
				cfg.Engines.Fofa.Email,
				cfg.Engines.Fofa.BaseURL,
			))
		}
	}
	if cfg.Engines.Hunter.Enabled {
		if len(cfg.Engines.Hunter.Cookies) > 0 && cfg.Engines.Hunter.APIKey == "" {
			registry.Register("hunter", engine.NewHunterAdapterWithCookie(ToEngineCookies(cfg.Engines.Hunter.Cookies)))
		} else {
			registry.Register("hunter", engine.NewHunterAdapter(cfg.Engines.Hunter.APIKey))
		}
	}
	if cfg.Engines.Quake.Enabled {
		if len(cfg.Engines.Quake.Cookies) > 0 && cfg.Engines.Quake.APIKey == "" {
			registry.Register("quake", engine.NewQuakeAdapterWithCookie(ToEngineCookies(cfg.Engines.Quake.Cookies)))
		} else {
			registry.Register("quake", engine.NewQuakeAdapter(cfg.Engines.Quake.APIKey))
		}
	}
	if cfg.Engines.Zoomeye.Enabled {
		if len(cfg.Engines.Zoomeye.Cookies) > 0 && cfg.Engines.Zoomeye.APIKey == "" {
			registry.Register("zoomeye", engine.NewZoomEyeAdapterWithCookie(ToEngineCookies(cfg.Engines.Zoomeye.Cookies)))
		} else {
			registry.Register("zoomeye", engine.NewZoomEyeAdapter(cfg.Engines.Zoomeye.APIKey))
		}
	}
	if cfg.Engines.Shodan.Enabled {
		registry.Register("shodan", engine.NewShodanAdapter(cfg.Engines.Shodan.APIKey))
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

// ToEngineCookies converts configuration cookies to adapter cookies.
func ToEngineCookies(cookies []config.Cookie) []engine.CookieConfig {
	result := make([]engine.CookieConfig, len(cookies))
	for i, cookie := range cookies {
		result[i] = engine.CookieConfig{
			Name:     cookie.Name,
			Value:    cookie.Value,
			Domain:   cookie.Domain,
			Path:     cookie.Path,
			HTTPOnly: cookie.HTTPOnly,
			Secure:   cookie.Secure,
		}
	}
	return result
}

// Components 汇总可选组件（ICP、PDTools）的本地健康快照。
//
// 两个入参都允许为 nil：nil 意味着组件没有装配，Status 会如实报 error，
// 而不是像过去那样把"对象非空"当成"可用"。这里不做任何网络调用，也不执行
// 外部工具——健康检查必须便宜且不消耗付费额度。
func Components(icpClient *icp.Client, pdTools *pdtools.Manager) map[string]health.Component {
	return map[string]health.Component{
		"icp":     icpClient.Status(),
		"pdtools": pdTools.Status(),
	}
}

// BuildSkillRegistry wires the Skill transport to the same service facade,
// engine registry and ICP client used by the HTTP API and CLI.
func BuildSkillRegistry(queryService *service.V2QueryService, registry *engine.EngineRegistry, icpClient *icp.Client) *skill.SkillRegistry {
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
	// 与引擎同理：上游没配置就不注册这个工具，注册一个必然报错的工具
	// 只会让使用者在工具列表里看到一个假选项。
	if icpClient != nil && icpClient.IsEnabled() {
		skillRegistry.Register(skill.NewICPSkill(icpClient))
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

func (a *QuotaManagerAdapter) GetQuotaStatus(engineName string) (map[string]interface{}, error) {
	quota, err := a.registry.GetQuotaStatusFor(context.Background(), engineName)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"engine":            quota.Engine,
		"has_api_key":       quota.HasAPIKey,
		"api_key_balance":   quota.APIKeyBalance,
		"balance_known":     quota.BalanceKnown,
		"is_browser_logged": quota.IsBrowserLogged,
		"last_check_time":   quota.LastCheckTime,
		"expires_at":        quota.ExpiresAt,
		"error":             quota.Error,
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
