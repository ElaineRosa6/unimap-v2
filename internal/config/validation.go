package config

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// validate 验证配置有效性
func (m *Manager) validate(config *Config) error {
	if config.Engines.Fofa.Enabled {
		// 有凭据列表时，api_key 可以为空：池子里的成员同样能完成查询。两者都没有才是配置残缺。
		if strings.TrimSpace(config.Engines.Fofa.APIKey) == "" && !hasListedCredential(config.Engines.Fofa.Credentials) {
			return fmt.Errorf("fofa engine enabled but api_key not set")
		}
		if engine.FofaRequiresEmail(config.Engines.Fofa.BaseURL) {
			if strings.TrimSpace(config.Engines.Fofa.APIKey) != "" && strings.TrimSpace(config.Engines.Fofa.Email) == "" {
				return fmt.Errorf("fofa official API requires email")
			}
			for index, credential := range config.Engines.Fofa.Credentials {
				if strings.TrimSpace(credential.Email) == "" {
					return fmt.Errorf("fofa official API requires email for credentials[%d]", index)
				}
			}
		}
	}
	for _, entry := range []struct {
		name string
		cfg  *EngineConfig
	}{
		{"quake", &config.Engines.Quake},
		{"zoomeye", &config.Engines.Zoomeye},
		{"hunter", &config.Engines.Hunter},
		{"fofa", &config.Engines.Fofa.EngineConfig},
		{"shodan", &config.Engines.Shodan},
	} {
		if err := validateCoreEngine(entry.name, entry.cfg); err != nil {
			return err
		}
	}

	// 验证 Web 配置
	if config.Web.CORS.MaxAge < 0 {
		return fmt.Errorf("web cors max_age must be greater than or equal to 0")
	}
	if config.Web.RateLimit.RequestsPerWindow <= 0 {
		return fmt.Errorf("web rate_limit requests_per_window must be greater than 0")
	}
	if config.Web.RateLimit.WindowSeconds <= 0 {
		return fmt.Errorf("web rate_limit window_seconds must be greater than 0")
	}
	if config.Web.RequestLimits.MaxBodyBytes <= 0 {
		return fmt.Errorf("web request_limits max_body_bytes must be greater than 0")
	}

	// Web 鉴权由 API Key 承担（web.auth.api_key_store），没有需要在此校验的开关。

	// system.* 的三项同样只有非负值有意义，负数在这里被拒绝而不是让运行期
	// 静默换成默认值：配置写错了该在启动时看到。
	if config.System.MaxConcurrent < 0 {
		return fmt.Errorf("system.max_concurrent must not be negative")
	}
	if config.System.RetryAttempts < 0 {
		return fmt.Errorf("system.retry_attempts must not be negative")
	}
	if config.System.RetryWaitMS < 0 {
		return fmt.Errorf("system.retry_wait_ms must not be negative")
	}
	if config.System.RetryMaxWaitMS < 0 {
		return fmt.Errorf("system.retry_max_wait_ms must not be negative")
	}
	// User-Agent 里出现控制字符（尤其是换行）会让请求头的边界失效。Go 的
	// http 层会拒绝这样的请求头，但那时错误发生在每次查询里；在加载配置
	// 时拒绝能一次说清。
	if strings.ContainsFunc(config.System.UserAgent, unicode.IsControl) {
		return fmt.Errorf("system.user_agent must not contain control characters")
	}

	// system.* 新增的旋钮同样只接受非负值：0 的含义是"用内置默认值"，
	// 负数在这里被拒绝，而不是让运行期静默换成默认值。
	nonNegative := []struct {
		name  string
		value int
	}{
		{"system.mode_timeouts.passive", config.System.ModeTimeouts.Passive},
		{"system.mode_timeouts.active", config.System.ModeTimeouts.Active},
		{"system.mode_timeouts.aggressive", config.System.ModeTimeouts.Aggressive},
		{"system.mode_timeouts.stealth", config.System.ModeTimeouts.Stealth},
		{"system.query_cache.ttl_seconds", config.System.QueryCache.TTLSeconds},
		{"system.query_cache.max_entries", config.System.QueryCache.MaxEntries},
		{"system.async_query.max_tasks", config.System.AsyncQuery.MaxTasks},
		{"system.async_query.timeout_seconds", config.System.AsyncQuery.TimeoutSeconds},
		{"system.credential_pool.max_attempts", config.System.CredentialPool.MaxAttempts},
		{"system.credential_pool.rate_limit_cooldown_seconds", config.System.CredentialPool.RateLimitCooldownSeconds},
		{"system.credential_pool.invalid_cooldown_seconds", config.System.CredentialPool.InvalidCooldownSeconds},
		{"system.credential_pool.quota_cooldown_seconds", config.System.CredentialPool.QuotaCooldownSeconds},
		{"system.pdtools_enrich_max_targets", config.System.PDToolsEnrichMaxTargets},
		{"pdtools.detect_timeout_ms", config.PDTools.DetectTimeoutMS},
		{"pdtools.max_output_bytes", config.PDTools.MaxOutputBytes},
		{"mcp.async_timeout_seconds", config.MCP.AsyncTimeoutSeconds},
		{"mcp.task_ttl_seconds", config.MCP.TaskTTLSeconds},
		{"mcp.max_tasks", config.MCP.MaxTasks},
		{"verifier.connect_timeout_seconds", config.Verifier.ConnectTimeoutSeconds},
		{"verifier.read_timeout_seconds", config.Verifier.ReadTimeoutSeconds},
		{"verifier.concurrency", config.Verifier.Concurrency},
		{"verifier.rate_limit_ms", config.Verifier.RateLimitMS},
		{"reachability.timeout_seconds", config.Reachability.TimeoutSeconds},
		{"reachability.concurrency", config.Reachability.Concurrency},
		{"reachability.max_domains", config.Reachability.MaxDomains},
		{"logging.max_size_mb", config.Logging.MaxSizeMB},
		{"logging.max_backups", config.Logging.MaxBackups},
		{"logging.max_age_days", config.Logging.MaxAgeDays},
		{"logging.buffer_size", config.Logging.BufferSize},
		{"evidence.max_entries_per_call", config.Evidence.MaxEntriesPerCall},
	}
	for _, entry := range nonNegative {
		if entry.value < 0 {
			return fmt.Errorf("%s must not be negative", entry.name)
		}
	}
	// HTTP 服务器超时同理：0 表示"用内置默认值"，负数被拒绝而不是让运行期
	// 静默换成默认值。
	for _, entry := range []struct {
		name  string
		value int
	}{
		{"web.server.read_header_timeout", config.Web.Server.ReadHeaderTimeout},
		{"web.server.write_timeout", config.Web.Server.WriteTimeout},
		{"web.server.idle_timeout", config.Web.Server.IdleTimeout},
	} {
		if entry.value < 0 {
			return fmt.Errorf("%s must not be negative", entry.name)
		}
	}
	// logging.level 写错要在启动时看到，而不是每次查日志才发现级别没变。
	// LOG_LEVEL 环境变量保持宽松（无法识别按 info），那是容器部署的容错。
	switch strings.ToLower(strings.TrimSpace(config.Logging.Level)) {
	case "", "debug", "info", "warn", "error", "fatal":
	default:
		return fmt.Errorf("logging.level must be one of debug/info/warn/error/fatal, got %q", config.Logging.Level)
	}

	if err := validateCredentialLists(config); err != nil {
		return err
	}
	if config.ICP.Enabled {
		// 限流参数只有非负值有意义。负数在这里被拒绝，而不是让 limiter 静默
		// 换成默认值：配置写错了就该在启动时看到，而不是以为改的生效了。
		if config.ICP.MaxConcurrent < 0 {
			return fmt.Errorf("icp.max_concurrent must not be negative")
		}
		if config.ICP.MinIntervalMS < 0 {
			return fmt.Errorf("icp.min_interval_ms must not be negative")
		}
		if config.ICP.MaxBackoffMS < 0 {
			return fmt.Errorf("icp.max_backoff_ms must not be negative")
		}
	}

	if config.Fengniao.Enabled {
		// 与空间搜索引擎同一条规则：有凭据列表时 api_key 可以为空，两者都没有
		// 才是配置残缺。base_url 留空会用内置的生产地址，不算残缺。
		if strings.TrimSpace(config.Fengniao.APIKey) == "" && !hasListedCredential(config.Fengniao.Credentials) {
			return fmt.Errorf("fengniao enabled but api_key not set")
		}
	}

	// Censys / DayDayMap / GitHub 与上面同一条规则：启用就必须至少有一把凭据
	// （api_key 或 credentials 里的任意一项）。base_url 留空由默认值补上。
	// qps / timeout 同样只接受非负值：这两个旋钮现在真的会被执行层读取，负数
	// 会让限速或超时静默失效，所以在这里拒绝而不是留到查询时。
	for _, entry := range []struct {
		name string
		cfg  *EngineConfig
	}{
		{"censys", &config.Censys},
		{"daydaymap", &config.DayDayMap},
		{"github", &config.GitHub},
	} {
		if !entry.cfg.Enabled {
			continue
		}
		if strings.TrimSpace(entry.cfg.APIKey) == "" && !hasListedCredential(entry.cfg.Credentials) {
			return fmt.Errorf("%s enabled but api_key not set", entry.name)
		}
		if entry.cfg.QPS < 0 {
			return fmt.Errorf("%s qps must not be negative", entry.name)
		}
		if entry.cfg.Timeout < 0 {
			return fmt.Errorf("%s timeout must not be negative", entry.name)
		}
	}

	if config.Recon.ExternalSources.CrtSh.TimeoutSeconds < 0 {
		return fmt.Errorf("recon.external_sources.crt_sh.timeout_seconds must not be negative")
	}
	if config.Recon.ExternalSources.CrtSh.MaxNames < 0 {
		return fmt.Errorf("recon.external_sources.crt_sh.max_names must not be negative")
	}

	return nil
}

func validateCoreEngine(name string, cfg *EngineConfig) error {
	if !cfg.Enabled {
		return nil
	}
	if cfg.BaseURL == "" {
		return fmt.Errorf("%s engine enabled but base_url not set", name)
	}
	if cfg.QPS <= 0 {
		return fmt.Errorf("%s engine qps must be greater than 0", name)
	}
	if cfg.Timeout <= 0 {
		return fmt.Errorf("%s engine timeout must be greater than 0", name)
	}
	return nil
}

// hasListedCredential 报告凭据列表里是否有至少一项带 Key 的成员。
func hasListedCredential(credentials []Credential) bool {
	for _, credential := range credentials {
		if strings.TrimSpace(credential.APIKey) != "" {
			return true
		}
	}
	return false
}

// validateCredentialLists 检查各引擎的 credentials 列表。槽位 id 重复会让
// "哪把 Key 正在冷却"无从回答；空槽位只会被运行期静默丢弃。这两类问题都应该
// 在配置加载时就被拒绝，而不是等到查询失败。
func validateCredentialLists(config *Config) error {
	engines := []struct {
		name        string
		credentials []Credential
	}{
		{"quake", config.Engines.Quake.Credentials},
		{"zoomeye", config.Engines.Zoomeye.Credentials},
		{"hunter", config.Engines.Hunter.Credentials},
		{"fofa", config.Engines.Fofa.Credentials},
		{"shodan", config.Engines.Shodan.Credentials},
		{"fengniao", config.Fengniao.Credentials},
		{"censys", config.Censys.Credentials},
		{"daydaymap", config.DayDayMap.Credentials},
		{"github", config.GitHub.Credentials},
	}
	for _, entry := range engines {
		// legacy 槽位是旧接口约定的位置；列表里再出现同一个 id，会让"这个槽位
		// 是谁"没有答案。
		seen := map[string]bool{credentials.LegacyCredentialID(entry.name): true}
		for index, credential := range entry.credentials {
			if strings.TrimSpace(credential.APIKey) == "" {
				return fmt.Errorf("%s engine credentials[%d] must set api_key", entry.name, index)
			}
			id := strings.TrimSpace(credential.ID)
			if id == "" {
				id = fmt.Sprintf("%s#%d", entry.name, index)
			}
			if seen[id] {
				return fmt.Errorf("%s engine credentials has duplicate id %q", entry.name, id)
			}
			seen[id] = true
		}
	}
	return nil
}
