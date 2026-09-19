package skill

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
)

type Skill interface {
	Name() string
	Description() string
	Version() string
	Execute(ctx context.Context, params map[string]interface{}) (interface{}, error)
	GetSchema() SkillSchema
	IsEnabled() bool
}

type SkillSchema struct {
	Name                 string              `json:"name"`
	Description          string              `json:"description"`
	Parameters           []ParameterSchema   `json:"parameters"`
	Returns              ReturnSchema        `json:"returns"`
	RequiredAlternatives []SchemaAlternative `json:"required_alternatives,omitempty"`
}

// SchemaAlternative describes one valid root-level input shape. Property
// constraints are scoped to this alternative so a legacy query can still be
// combined with an empty queries map without making the schema reject it.
type SchemaAlternative struct {
	Required              []string       `json:"required,omitempty"`
	PropertyMinProperties map[string]int `json:"property_min_properties,omitempty"`
}

type ParameterSchema struct {
	Name                     string      `json:"name"`
	Type                     string      `json:"type"`
	Description              string      `json:"description"`
	Required                 bool        `json:"required"`
	Default                  interface{} `json:"default,omitempty"`
	ItemsType                string      `json:"items_type,omitempty"`
	AdditionalPropertiesType string      `json:"additional_properties_type,omitempty"`
	MinProperties            int         `json:"min_properties,omitempty"`
	MinLength                int         `json:"min_length,omitempty"`
}

// ReturnSchema 只描述"成功返回"的结构和语义。失败用错误码表达，空结果和
// 部分成功属于成功返回的一部分，写在这里而不是靠调用方猜。
type ReturnSchema struct {
	Type        string                 `json:"type"`
	Description string                 `json:"description"`
	Properties  map[string]interface{} `json:"properties,omitempty"`
	Required    []string               `json:"required,omitempty"`
}

type SkillMetadata struct {
	Name        string
	Description string
	Version     string
	Author      string
	Tags        []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type QuerySkill struct {
	queryService QueryService
	quotaManager QuotaManager
}

// QueryOptions carries the execution constraints the caller may select. The
// engine-native queries stay the caller's responsibility.
//
// PageSize is the upstream page width; MaxAssets is the budget for the final
// result set. They are different limits, and both are part of the facade cache
// key, so callers that leave them at their defaults share one cached entry
// across transports instead of each transport inventing its own.
type QueryOptions struct {
	Queries        map[string]string
	Mode           string
	PageSize       int
	MaxAssets      int
	Page           int
	VerifyAlive    bool
	MinReliability int
}

// NativeQueryResult is the facade's answer to one native query: the processed
// assets, the per-engine evidence and the run-level outcome. It is a struct
// rather than a return list because the outcome and the sources belong
// together: a caller that sees per-engine errors must also see that the run
// was partial rather than successful.
type NativeQueryResult struct {
	// Assets are the processed assets. They stay interface{} because the Skill
	// only serialises them: the declared output schema is the contract, not a
	// Go type shared across transports.
	Assets interface{}
	// Errors lists per-engine failures as "engine: reason"; empty when every
	// engine answered.
	Errors []string
	// Sources is the per-engine evidence keyed by engine name.
	Sources map[string]executor.EngineResultStats
	// Outcome is how the run ended (succeeded / partial / failed / canceled /
	// timed_out). The facade always sets it; an empty value means the
	// implementation did not classify the run, and the declared schema rejects
	// that instead of letting it pass as success.
	Outcome executor.Outcome
}

type QueryService interface {
	ExecuteNativeQuery(context.Context, QueryOptions) (NativeQueryResult, error)
	ResolveEngines(engines []string) []string
}

type QuotaManager interface {
	CheckQuota(engine string) (bool, string)
	GetQuotaStatus(ctx context.Context, engine string) (map[string]interface{}, error)
}

func NewQuerySkill(qs QueryService, qm QuotaManager) *QuerySkill {
	return &QuerySkill{
		queryService: qs,
		quotaManager: qm,
	}
}

func (s *QuerySkill) Name() string {
	return "query_assets"
}

func (s *QuerySkill) Description() string {
	return "Execute asset discovery queries across multiple search engines. Queries are engine-native and every engine spells them differently: call get_engine_info for each engine's operators, field names, quoting rules and examples"
}

func (s *QuerySkill) Version() string {
	return "2.0.0"
}

func (s *QuerySkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	queries, err := s.resolveQueries(params)
	if err != nil {
		return nil, err
	}

	engines := sortedQueryNames(queries)
	allowed, reason := s.checkQuota(engines)
	if !allowed {
		return nil, ErrQuotaExceeded(reason)
	}

	maxAssets := s.getInt(params, "max_assets", 1000)
	result, err := s.queryService.ExecuteNativeQuery(ctx, QueryOptions{
		Queries:        queries,
		Mode:           s.getString(params, "mode", string(executor.ModePassive)),
		PageSize:       s.getInt(params, "page_size", 50),
		MaxAssets:      maxAssets,
		Page:           s.getInt(params, "page", 1),
		VerifyAlive:    s.getBool(params, "verify_alive", false),
		MinReliability: s.getInt(params, "min_reliability", 0),
	})
	if err != nil {
		return nil, err
	}

	return s.queryResult(result), nil
}

// resolveQueries accepts either explicit per-engine native queries or the
// legacy single query broadcast to the resolved engines.
func (s *QuerySkill) resolveQueries(params map[string]interface{}) (map[string]string, error) {
	if nativeQueries, provided, err := s.getStringMap(params, "queries"); err != nil {
		return nil, err
	} else if provided && len(nativeQueries) > 0 {
		return nativeQueries, nil
	}

	query, ok := params["query"].(string)
	if !ok || query == "" {
		return nil, ErrMissingParameter("query")
	}

	// 请求的引擎和实际启用的引擎是两回事：一个都没解析出来时必须说清楚是
	// "引擎没启用"，而不是把空映射丢给 facade，让它回一句"没指定查询"。
	requested := s.getStringSlice(params, "engines")
	engines := s.queryService.ResolveEngines(requested)
	if len(engines) == 0 {
		return nil, ErrNoAvailableEngine(requested, s.queryService.ResolveEngines(nil))
	}

	queries := make(map[string]string, len(engines))
	for _, engine := range engines {
		queries[engine] = query
	}
	return queries, nil
}

func (s *QuerySkill) queryResult(result NativeQueryResult) map[string]interface{} {
	// 契约把 errors/engine_stats 声明为 array/object；nil 切片和 nil map 会
	// 序列化成 null，和声明对不上。这里统一归一成空集合。
	errors := result.Errors
	if errors == nil {
		errors = []string{}
	}
	sources := result.Sources
	if sources == nil {
		sources = map[string]executor.EngineResultStats{}
	}
	// engine_stats 是既有契约（逐引擎条数），sources 是新增的逐引擎完整度
	// 证据。两者同源，保留前者只为不破坏已有调用方。
	engineStats := make(map[string]int, len(sources))
	for name, source := range sources {
		engineStats[name] = source.TotalAssets
	}
	// outcome 与 REST/MCP 同一套词表：空结果只要每台引擎都答了就是 succeeded，
	// 逐引擎失败是 partial，全部失败才是 failed。
	return map[string]interface{}{
		"assets":       result.Assets,
		"total":        len(s.toAssetList(result.Assets)),
		"engine_stats": engineStats,
		"errors":       errors,
		"sources":      sources,
		"outcome":      string(result.Outcome),
	}
}

func (s *QuerySkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "query_assets",
		Description: "Execute asset discovery queries across multiple search engines. Queries are engine-native and every engine spells them differently: call get_engine_info for each engine's operators, field names, quoting rules and examples",
		Parameters: []ParameterSchema{
			{
				Name:        "query",
				Type:        "string",
				Description: "Legacy query in engine-native syntax; used with optional engines. See get_engine_info for the syntax of the engine you target",
				Required:    false,
				MinLength:   1,
			},
			{
				Name:                     "queries",
				Type:                     "object",
				Description:              "Map of engine names to engine-native queries; a non-empty map takes precedence over query. Each engine has its own syntax — call get_engine_info for the operators, field names and examples",
				Required:                 false,
				AdditionalPropertiesType: "string",
			},
			{
				Name:        "engines",
				Type:        "array",
				Description: "List of engines to query (fofa, hunter, quake, zoomeye, shodan)",
				Required:    false,
				Default:     []string{"fofa"},
				ItemsType:   "string",
			},
			{
				Name:        "max_assets",
				Type:        "integer",
				Description: "Budget for how many assets the whole query should return per engine. This used to double as the upstream page size; it no longer does — set page_size to control the upstream request width, and keep max_assets for the result budget",
				Required:    false,
				Default:     1000,
			},
			{
				Name:        "page_size",
				Type:        "integer",
				Description: "Upstream page width requested from every engine, clamped to each engine's own limit and to max_assets. Only one page is fetched per call: this is not auto-pagination. Default 50",
				Required:    false,
				Default:     50,
			},
			{
				Name:        "page",
				Type:        "integer",
				Description: "1-based upstream page (continuation) to fetch from every engine. Default 1. The response's sources[].pagination reports which page was fetched and whether more matches exist",
				Required:    false,
				Default:     1,
			},
			{
				Name:        "mode",
				Type:        "string",
				Description: "Execution mode: passive (query only), active (port verify + annotation), aggressive (port verify + annotation + PDTools), stealth (first engine only, minimal footprint)",
				Required:    false,
				Default:     "passive",
			},
			{
				Name:        "verify_alive",
				Type:        "boolean",
				Description: "Probe ports for liveness even in passive mode",
				Required:    false,
				Default:     false,
			},
			{
				Name:        "min_reliability",
				Type:        "integer",
				Description: "Drop assets below this reliability level (0-3, where 3 is highest). Levels above 0 require verification: pair with verify_alive or an active/aggressive mode, otherwise unverified assets stay at L0 and are filtered out",
				Required:    false,
				Default:     0,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "Successful calls return processed assets plus per-engine counts and in-band per-engine errors. Zero matches is success with an empty assets array and total 0 — not an error. One engine failing shows up in errors and leaves the other engines' assets intact; the call only fails as a whole when the request is invalid, no requested engine is enabled, the quota check fails, or every engine is unreachable. Only one upstream page is fetched per engine: read sources[].pagination to see whether the match set was exhausted, and page/page_size to fetch more. Read outcome for the run-level verdict: every engine answering (even with zero matches) is succeeded, one engine failing makes the run partial, and no engine answering makes it failed.",
			Required:    []string{"assets", "total", "engine_stats", "errors", "sources", "outcome"},
			Properties: map[string]interface{}{
				"assets":       arrayProp("Deduplicated assets ordered by reliability (3 = strongest evidence). Fields the pipeline could not fill are omitted", assetSchema()),
				"total":        scalarProp("integer", "Number of assets in this response"),
				"engine_stats": mapProp("Assets contributed by each queried engine", scalarProp("integer", "")),
				"errors":       stringListProp("Per-engine failures as \"engine: reason\"; empty when every engine answered"),
				"sources":      mapProp("Per-engine completeness evidence keyed by engine name; engine_stats is the same data reduced to asset counts. pagination.has_more_known=false means completeness is unknown, not that the result is complete", engineSourceSchema()),
				"outcome":      enumProp("string", "How the run ended: succeeded (every requested engine answered, including zero matches), partial (some answered, some failed), failed (no engine answered), canceled or timed_out. Read this instead of inferring success from an empty errors array, and read sources[] for which engine failed", string(executor.OutcomeSucceeded), string(executor.OutcomePartial), string(executor.OutcomeFailed), string(executor.OutcomeCanceled), string(executor.OutcomeTimedOut)),
			},
		},
		RequiredAlternatives: []SchemaAlternative{
			{Required: []string{"query"}},
			{
				Required:              []string{"queries"},
				PropertyMinProperties: map[string]int{"queries": 1},
			},
		},
	}
}

func (s *QuerySkill) IsEnabled() bool {
	return true
}

func (s *QuerySkill) checkQuota(engines []string) (bool, string) {
	if s.quotaManager == nil {
		return true, ""
	}
	for _, engine := range engines {
		allowed, reason := s.quotaManager.CheckQuota(engine)
		if !allowed {
			return false, reason
		}
	}
	return true, ""
}

func (s *QuerySkill) getStringSlice(params map[string]interface{}, key string) []string {
	if v, ok := params[key].([]string); ok {
		return v
	}
	if v, ok := params[key].([]interface{}); ok {
		result := make([]string, len(v))
		for i, item := range v {
			if s, ok := item.(string); ok {
				result[i] = s
			}
		}
		return result
	}
	return []string{}
}

func (s *QuerySkill) getStringMap(params map[string]interface{}, key string) (map[string]string, bool, error) {
	raw, exists := params[key]
	if !exists || raw == nil {
		return nil, false, nil
	}

	switch value := raw.(type) {
	case map[string]string:
		result := make(map[string]string, len(value))
		for name, query := range value {
			result[name] = query
		}
		return result, true, nil
	case map[string]interface{}:
		result := make(map[string]string, len(value))
		for name, query := range value {
			text, ok := query.(string)
			if !ok {
				return nil, true, ErrInvalidParameter(key)
			}
			result[name] = text
		}
		return result, true, nil
	default:
		return nil, true, ErrInvalidParameter(key)
	}
}

func sortedQueryNames(queries map[string]string) []string {
	names := make([]string, 0, len(queries))
	for name := range queries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (s *QuerySkill) getInt(params map[string]interface{}, key string, defaultVal int) int {
	if v, ok := params[key].(float64); ok {
		return int(v)
	}
	if v, ok := params[key].(int); ok {
		return v
	}
	return defaultVal
}

func (s *QuerySkill) getString(params map[string]interface{}, key string, defaultVal string) string {
	if v, ok := params[key].(string); ok && v != "" {
		return v
	}
	return defaultVal
}

func (s *QuerySkill) getBool(params map[string]interface{}, key string, defaultVal bool) bool {
	if v, ok := params[key].(bool); ok {
		return v
	}
	return defaultVal
}

func (s *QuerySkill) toAssetList(assets interface{}) []interface{} {
	if v, ok := assets.([]interface{}); ok {
		return v
	}
	value := reflect.ValueOf(assets)
	if value.Kind() != reflect.Slice && value.Kind() != reflect.Array {
		return nil
	}
	result := make([]interface{}, value.Len())
	for i := 0; i < value.Len(); i++ {
		result[i] = value.Index(i).Interface()
	}
	return result
}

type QuotaSkill struct {
	quotaManager   QuotaManager
	engineRegistry EngineRegistry
}

type EngineRegistry interface {
	ListAdapters() []string
	GetAdapter(name string) (engine.EngineAdapter, error)
}

func NewQuotaSkill(qm QuotaManager, er EngineRegistry) *QuotaSkill {
	return &QuotaSkill{
		quotaManager:   qm,
		engineRegistry: er,
	}
}

func (s *QuotaSkill) Name() string {
	return "check_quota"
}

func (s *QuotaSkill) Description() string {
	return "Check quota status for search engines"
}

func (s *QuotaSkill) Version() string {
	return "2.0.0"
}

func (s *QuotaSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	engine := s.getString(params, "engine", "")

	if engine != "" {
		status, err := s.quotaManager.GetQuotaStatus(ctx, engine)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"engine": engine,
			"status": status,
		}, nil
	}

	engines := s.engineRegistry.ListAdapters()
	statusMap := make(map[string]interface{})

	for _, e := range engines {
		status, err := s.quotaManager.GetQuotaStatus(ctx, e)
		if err != nil {
			// 查不到就如实说查不到：把整台引擎从结果里删掉，会让调用方把
			// "没数据"读成"没问题"。
			statusMap[e] = map[string]interface{}{
				"engine":        e,
				"balance_known": false,
				"error":         err.Error(),
			}
			continue
		}
		statusMap[e] = status
	}

	return map[string]interface{}{
		"engines": engines,
		"status":  statusMap,
	}, nil
}

func (s *QuotaSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "check_quota",
		Description: "Check quota status for search engines",
		Parameters: []ParameterSchema{
			{
				Name:        "engine",
				Type:        "string",
				Description: "Specific engine name (optional, returns all if empty)",
				Required:    false,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "With engine given the response is {engine, status} for that engine; without it, {engines, status} where status is keyed by engine name. A lookup that fails for one engine never fails the whole call: in the all-engines form that engine still appears, with balance_known=false and the reason in error, rather than being dropped. api_key_balance is only meaningful when balance_known is true; a zero balance with balance_known=false is unknown, not an exhausted quota.",
			Required:    []string{"status"},
			Properties: map[string]interface{}{
				"engine":  scalarProp("string", "Echo of the requested engine; absent when all engines were requested"),
				"engines": stringListProp("Enabled engine names; absent when a single engine was requested"),
				// anyOf 而不是 oneOf：一个配额对象同样满足"按引擎名索引的对象"
				// 分支，两个分支本来就会同时命中，oneOf 会把合法返回判成非法。
				"status": map[string]interface{}{
					"description": "Quota detail. Single-engine form is one quota object; all-engines form maps engine name to quota object",
					"anyOf": []interface{}{
						quotaSchema(),
						mapProp("Quota per engine", quotaSchema()),
					},
				},
			},
		},
	}
}

func (s *QuotaSkill) IsEnabled() bool {
	return true
}

func (s *QuotaSkill) getString(params map[string]interface{}, key string, defaultVal string) string {
	if v, ok := params[key].(string); ok {
		return v
	}
	return defaultVal
}

type EngineSkill struct {
	engineRegistry EngineRegistry
}

func NewEngineSkill(er EngineRegistry) *EngineSkill {
	return &EngineSkill{
		engineRegistry: er,
	}
}

func (s *EngineSkill) Name() string {
	return "get_engine_info"
}

func (s *EngineSkill) Description() string {
	return "Get information about search engine capabilities: per-engine query syntax (operators, field format, quoting rules, examples), supported fields, rate limits and cost model. Call this before writing engine-native queries"
}

func (s *EngineSkill) Version() string {
	return "2.0.0"
}

func (s *EngineSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	engine := s.getString(params, "engine", "")

	if engine != "" {
		adapter, err := s.engineRegistry.GetAdapter(engine)
		if err != nil {
			return nil, err
		}
		return s.getAdapterInfo(adapter), nil
	}

	engines := s.engineRegistry.ListAdapters()
	infoMap := make(map[string]interface{})

	for _, e := range engines {
		if adapter, err := s.engineRegistry.GetAdapter(e); err == nil {
			infoMap[e] = s.getAdapterInfo(adapter)
		}
	}

	return map[string]interface{}{
		"engines": engines,
		"info":    infoMap,
	}, nil
}

func (s *EngineSkill) getAdapterInfo(adapter engine.EngineAdapter) map[string]interface{} {
	meta := adapter.Meta()
	capabilities := adapter.Capabilities()
	return map[string]interface{}{
		"name":             meta.Name,
		"type":             meta.Type,
		"auth_method":      meta.AuthMethod,
		"query_syntax":     capabilities.QuerySyntax,
		"supported_fields": capabilities.SupportedFields,
		"strengths":        capabilities.Strengths,
		"rate_limit": map[string]interface{}{
			"qps":                 meta.RateLimit.QPS,
			"requests_per_minute": meta.RateLimit.RequestsPerMinute,
			"requests_per_day":    meta.RateLimit.RequestsPerDay,
		},
		"cost_model": map[string]interface{}{
			"cost_per_query": meta.CostModel.CostPerQuery,
			"cost_per_asset": meta.CostModel.CostPerAsset,
			"free_quota":     meta.CostModel.FreeQuota,
		},
		"enabled": meta.Enabled,
	}
}

func (s *EngineSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "get_engine_info",
		Description: "Get information about search engine capabilities: per-engine query syntax (operators, field format, quoting rules, examples), supported fields, rate limits and cost model. Call this before writing engine-native queries",
		Parameters: []ParameterSchema{
			{
				Name:        "engine",
				Type:        "string",
				Description: "Specific engine name (optional, returns all if empty)",
				Required:    false,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "With engine given the response IS that engine's information object; without it, {engines, info} where info maps engine name to that same object. Only enabled engines appear. query_syntax is the material to read before writing engine-native queries — the five engines disagree on connectors, field separators and quoting, and an empty field there is a real gap rather than a formatting choice.",
			Properties: map[string]interface{}{
				"engines":          stringListProp("Enabled engine names; absent when a single engine was requested"),
				"info":             mapProp("Engine information keyed by engine name; absent when a single engine was requested", engineInfoSchema()),
				"name":             scalarProp("string", "Engine name (single-engine form)"),
				"type":             scalarProp("string", "Engine category (single-engine form)"),
				"auth_method":      scalarProp("string", "Authentication method (single-engine form)"),
				"query_syntax":     querySyntaxSchema(),
				"supported_fields": stringListProp("Field names this engine accepts (single-engine form)"),
				"strengths":        stringListProp("What this engine is good at (single-engine form)"),
				"rate_limit":       rateLimitSchema(),
				"cost_model":       costModelSchema(),
				"enabled":          scalarProp("boolean", "Whether the adapter is enabled (single-engine form)"),
			},
		},
	}
}

func (s *EngineSkill) IsEnabled() bool {
	return true
}

func (s *EngineSkill) getString(params map[string]interface{}, key string, defaultVal string) string {
	if v, ok := params[key].(string); ok {
		return v
	}
	return defaultVal
}

type SkillRegistry struct {
	skills map[string]Skill
}

func NewSkillRegistry() *SkillRegistry {
	return &SkillRegistry{
		skills: make(map[string]Skill),
	}
}

func (r *SkillRegistry) Register(skill Skill) {
	r.skills[skill.Name()] = skill
}

func (r *SkillRegistry) Get(name string) (Skill, error) {
	skill, ok := r.skills[name]
	if !ok {
		return nil, ErrSkillNotFound(name)
	}
	return skill, nil
}

func (r *SkillRegistry) List() []string {
	names := make([]string, 0, len(r.skills))
	for name := range r.skills {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *SkillRegistry) ListEnabled() []Skill {
	enabled := make([]Skill, 0)
	for _, name := range r.List() {
		skill := r.skills[name]
		if skill.IsEnabled() {
			enabled = append(enabled, skill)
		}
	}
	return enabled
}

type SkillError struct {
	Code    string
	Message string
}

func (e *SkillError) Error() string {
	return e.Message
}

func ErrMissingParameter(name string) error {
	return &SkillError{
		Code:    "MISSING_PARAMETER",
		Message: "missing required parameter: " + name,
	}
}

func ErrInvalidParameter(name string) error {
	return &SkillError{
		Code:    "INVALID_PARAMETER",
		Message: "invalid parameter: " + name,
	}
}

// ErrNoAvailableEngine 表示请求的引擎没有任何一个处于启用状态。
// requested 为空时说明调用方没有指定引擎，此时可用的引擎集合本身就是空的。
func ErrNoAvailableEngine(requested, available []string) error {
	if len(available) == 0 {
		return &SkillError{
			Code:    "NO_ENGINE_AVAILABLE",
			Message: "no engine is enabled: enable at least one engine under 'engines' in the configuration and restart the service",
		}
	}
	return &SkillError{
		Code:    "NO_ENGINE_AVAILABLE",
		Message: fmt.Sprintf("none of the requested engines are enabled: %s (available: %s)", strings.Join(requested, ", "), strings.Join(available, ", ")),
	}
}

// ErrICPQueryFailed 包装 ICP 上游的失败原因，保留上游原文（含具体是哪种类型查不到、是否被验证码拦住）。
func ErrICPQueryFailed(err error) error {
	return &SkillError{
		Code:    "ICP_QUERY_FAILED",
		Message: "ICP query failed: " + err.Error(),
	}
}

// ErrCompanyQueryFailed 包装企业查询上游的失败原因，保留上游原文（凭据被拒、
// 额度用尽、维度参数错、超时都会走到这里）。
func ErrCompanyQueryFailed(err error) error {
	return &SkillError{
		Code:    "COMPANY_QUERY_FAILED",
		Message: "company query failed: " + err.Error(),
	}
}

// ErrCompanyPageFailed 包装爱企查页面抓取的失败原因，保留原文（没有可用浏览器
// profile、安全验证页、页面结构变了都会走到这里）。
func ErrCompanyPageFailed(err error) error {
	return &SkillError{
		Code:    "COMPANY_PAGE_FAILED",
		Message: "company page fetch failed: " + err.Error(),
	}
}

func ErrQuotaExceeded(reason string) error {
	return &SkillError{
		Code:    "QUOTA_EXCEEDED",
		Message: "quota exceeded: " + reason,
	}
}

func ErrSkillNotFound(name string) error {
	return &SkillError{
		Code:    "SKILL_NOT_FOUND",
		Message: "skill not found: " + name,
	}
}
