package skill

import (
	"context"
	"time"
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
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Parameters  []ParameterSchema `json:"parameters"`
	Returns     ReturnSchema     `json:"returns"`
}

type ParameterSchema struct {
	Name        string      `json:"name"`
	Type        string      `json:"type"`
	Description string      `json:"description"`
	Required    bool        `json:"required"`
	Default     interface{} `json:"default,omitempty"`
}

type ReturnSchema struct {
	Type        string `json:"type"`
	Description string `json:"description"`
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

type QueryService interface {
	ExecuteQuery(query string, engines []string, pageSize int) (interface{}, []string, map[string]int, error)
	ResolveEngines(engines []string) []string
}

type QuotaManager interface {
	CheckQuota(engine string) (bool, string)
	ConsumeQuota(engine string, amount int) error
	GetQuotaStatus(engine string) (map[string]interface{}, error)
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
	return "Execute asset discovery queries across multiple search engines"
}

func (s *QuerySkill) Version() string {
	return "2.0.0"
}

func (s *QuerySkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	query, ok := params["query"].(string)
	if !ok || query == "" {
		return nil, ErrMissingParameter("query")
	}

	engines := s.queryService.ResolveEngines(s.getStringSlice(params, "engines"))
	maxAssets := s.getInt(params, "max_assets", 1000)

	allowed, reason := s.checkQuota(engines)
	if !allowed {
		return nil, ErrQuotaExceeded(reason)
	}

	assets, errors, engineStats, err := s.queryService.ExecuteQuery(query, engines, maxAssets)
	if err != nil {
		return nil, err
	}

	s.consumeQuota(engines, assets)

	return map[string]interface{}{
		"assets":       assets,
		"total":        len(s.toAssetList(assets)),
		"engine_stats": engineStats,
		"errors":       errors,
	}, nil
}

func (s *QuerySkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "query_assets",
		Description: "Execute asset discovery queries across multiple search engines",
		Parameters: []ParameterSchema{
			{
				Name:        "query",
				Type:        "string",
				Description: "Search query in engine-native syntax",
				Required:    true,
			},
			{
				Name:        "engines",
				Type:        "array",
				Description: "List of engines to query (fofa, hunter, quake, zoomeye)",
				Required:    false,
				Default:     []string{"fofa"},
			},
			{
				Name:        "max_assets",
				Type:        "integer",
				Description: "Maximum number of assets to return",
				Required:    false,
				Default:     1000,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "Search results with assets and statistics",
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

func (s *QuerySkill) consumeQuota(engines []string, assets interface{}) {
	if s.quotaManager == nil {
		return
	}
	count := len(s.toAssetList(assets))
	for _, engine := range engines {
		s.quotaManager.ConsumeQuota(engine, count)
	}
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

func (s *QuerySkill) getInt(params map[string]interface{}, key string, defaultVal int) int {
	if v, ok := params[key].(float64); ok {
		return int(v)
	}
	if v, ok := params[key].(int); ok {
		return v
	}
	return defaultVal
}

func (s *QuerySkill) toAssetList(assets interface{}) []interface{} {
	if v, ok := assets.([]interface{}); ok {
		return v
	}
	return []interface{}{}
}

type QuotaSkill struct {
	quotaManager QuotaManager
	engineRegistry EngineRegistry
}

type EngineRegistry interface {
	ListAdapters() []string
	GetAdapter(name string) (interface{}, error)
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
		status, err := s.quotaManager.GetQuotaStatus(engine)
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
		if status, err := s.quotaManager.GetQuotaStatus(e); err == nil {
			statusMap[e] = status
		}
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
			Description: "Quota status information",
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
	return "Get information about search engine capabilities"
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

func (s *EngineSkill) getAdapterInfo(adapter interface{}) map[string]interface{} {
	meta := s.getMeta(adapter)
	return map[string]interface{}{
		"name":         meta.Name,
		"type":         meta.Type,
		"auth_method":  meta.AuthMethod,
		"query_syntax": meta.QuerySyntax,
		"rate_limit": map[string]interface{}{
			"qps":                meta.RateLimit.QPS,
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

type MetaGetter interface {
	Meta() interface{}
}

func (s *EngineSkill) getMeta(adapter interface{}) MetaInfo {
	if mg, ok := adapter.(MetaGetter); ok {
		if m, ok := mg.Meta().(MetaInfo); ok {
			return m
		}
	}
	return MetaInfo{}
}

type MetaInfo struct {
	Name        string
	Type        string
	AuthMethod  string
	QuerySyntax string
	RateLimit   RateLimitInfo
	CostModel   CostModelInfo
	Enabled     bool
}

type RateLimitInfo struct {
	QPS                int
	RequestsPerMinute  int
	RequestsPerDay     int
}

type CostModelInfo struct {
	CostPerQuery float64
	CostPerAsset float64
	FreeQuota    int
}

func (s *EngineSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "get_engine_info",
		Description: "Get information about search engine capabilities",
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
			Description: "Engine capabilities and configuration",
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
	return names
}

func (r *SkillRegistry) ListEnabled() []Skill {
	enabled := make([]Skill, 0)
	for _, skill := range r.skills {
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
