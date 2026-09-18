package engine

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// EngineMeta contains engine metadata
type EngineMeta struct {
	Name         string          `yaml:"name"`
	Type         EngineType      `yaml:"type"`
	AuthMethod   AuthMethod      `yaml:"auth_method"`
	RateLimit    RateLimitConfig `yaml:"rate_limit"`
	CostModel    CostModel       `yaml:"cost_model"`
	ResultFields []FieldMapping  `yaml:"result_fields"`
	Enabled      bool            `yaml:"enabled"`
}

// EngineType represents the engine type
type EngineType string

const (
	EngineTypeAPI     EngineType = "api"
	EngineTypeBrowser EngineType = "browser"
	EngineTypeBoth    EngineType = "both"
)

// AuthMethod represents the authentication method
type AuthMethod string

const (
	AuthMethodAPIKey AuthMethod = "api_key"
	AuthMethodCookie AuthMethod = "cookie"
	AuthMethodNone   AuthMethod = "none"
)

// RateLimitConfig contains rate limiting configuration
type RateLimitConfig struct {
	QPS               int `yaml:"qps"`
	RequestsPerMinute int `yaml:"requests_per_minute"`
	RequestsPerDay    int `yaml:"requests_per_day"`
}

// CostModel contains pricing/cost information
type CostModel struct {
	CostPerQuery float64 `yaml:"cost_per_query"`
	CostPerAsset float64 `yaml:"cost_per_asset"`
	FreeQuota    int     `yaml:"free_quota"`
}

// FieldMapping maps engine fields to unified fields
type FieldMapping struct {
	Unified string `yaml:"unified"`
	Engine  string `yaml:"engine"`
}

// EngineAdapter is the core interface for all engine adapters
type EngineAdapter interface {
	// Meta returns engine metadata
	Meta() EngineMeta

	// Capabilities returns detailed engine capabilities for LLM
	Capabilities() EngineCapabilities

	// Authenticate initializes authentication for the engine
	Authenticate(ctx context.Context) error

	// Search executes a search query (receives engine-native syntax)
	Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error)

	// GetQuota returns current quota/balance information
	GetQuota(ctx context.Context) (*QuotaStatus, error)

	// IsAuthenticated checks if the engine is currently authenticated
	IsAuthenticated() bool

	// SetProxy configures an HTTP proxy for the adapter's underlying client.
	// An empty proxyURL is a no-op, leaving the client unchanged.
	SetProxy(proxyURL string)
}

// SearchOptions contains search execution options
type SearchOptions struct {
	MaxAssets int
	Page      int
	PageSize  int
}

// SearchResult is the unified search result structure
type SearchResult struct {
	Assets    []*model.Asset
	Total     int
	Stats     *SearchStats
	QuotaUsed map[string]float64
	Error     string
}

// SearchStats contains search execution statistics
type SearchStats struct {
	EnginesUsed   []string
	Channel       string
	ExecutionTime time.Duration
}

// EngineCapabilities describes engine capabilities for LLM
type EngineCapabilities struct {
	Name            string          `json:"name"`
	QuerySyntax     QuerySyntaxInfo `json:"query_syntax"`
	SupportedFields []string        `json:"supported_fields"`
	Strengths       []string        `json:"strengths"`
	RateLimit       RateLimitConfig `json:"rate_limit"`
	CostModel       CostModel       `json:"cost_model"`
}

// QuerySyntaxInfo is the per-engine cheat sheet handed to callers (including
// LLMs) that must write engine-native queries. Every field answers one
// question the five engines answer differently, so an empty field is a real
// gap rather than a cosmetic omission.
type QuerySyntaxInfo struct {
	Operators       string `json:"operators"`
	FieldFormat     string `json:"field_format"`
	Quoting         string `json:"quoting"`
	ExampleSimple   string `json:"example_simple"`
	ExampleCombined string `json:"example_combined"`
	ExampleComplex  string `json:"example_complex"`
	Notes           string `json:"notes"`
}

// QuotaStatus contains quota/balance information
type QuotaStatus struct {
	Engine    string `json:"engine"`
	HasAPIKey bool   `json:"has_api_key"`
	// APIKeyBalance 只有在 BalanceKnown 为 true 时才是一个已确认的数字。
	APIKeyBalance float64 `json:"api_key_balance"`
	// BalanceKnown 区分"余额已确认为 N"与"余额未知"。上游查询失败、返回非
	// 200 或没走到余额解析时它是 false，此时 APIKeyBalance 的零值只代表零值，
	// 不代表额度耗尽——把它当成耗尽会把上游故障放大成错误的换 Key 轮换。
	BalanceKnown    bool      `json:"balance_known"`
	IsBrowserLogged bool      `json:"is_browser_logged"`
	LastCheckTime   time.Time `json:"last_check_time"`
	ExpiresAt       time.Time `json:"expires_at"`
	// Error 只出现在聚合查询里：这台引擎本次没查到配额，原因是这里写的内容。
	// 单引擎查询仍然直接返回 error，不用这个字段掩饰失败。
	Error string `json:"error,omitempty"`
}

// EngineRegistry manages engine adapter registration
type EngineRegistry struct {
	mu       sync.RWMutex
	adapters map[string]EngineAdapter
	plugins  map[string]*PluginConfig
}

// PluginConfig contains dynamic plugin configuration
type PluginConfig struct {
	Name   string                 `yaml:"name"`
	Path   string                 `yaml:"path"`
	Config map[string]interface{} `yaml:"config"`
}

// NewEngineRegistry creates a new engine registry
func NewEngineRegistry() *EngineRegistry {
	return &EngineRegistry{
		adapters: make(map[string]EngineAdapter),
		plugins:  make(map[string]*PluginConfig),
	}
}

// Register adds an engine adapter to the registry
func (r *EngineRegistry) Register(name string, adapter EngineAdapter) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[name] = adapter
}

// LoadPlugin loads a plugin from configuration
func (r *EngineRegistry) LoadPlugin(config PluginConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.plugins[config.Name] = &config
	return nil
}

// GetAdapter returns an engine adapter by name
func (r *EngineRegistry) GetAdapter(name string) (EngineAdapter, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	adapter, exists := r.adapters[name]
	if !exists {
		return nil, ErrAdapterNotFound
	}
	return adapter, nil
}

// ListAdapters returns all registered adapter names
func (r *EngineRegistry) ListAdapters() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.adapters))
	for name := range r.adapters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// HasAdapter checks if an adapter exists
func (r *EngineRegistry) HasAdapter(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, exists := r.adapters[name]
	return exists
}

// ListAuthenticated returns all authenticated adapter names
func (r *EngineRegistry) ListAuthenticated() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.adapters))
	for name, adapter := range r.adapters {
		if adapter.IsAuthenticated() {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// GetCapabilities returns capabilities for all registered adapters
func (r *EngineRegistry) GetCapabilities() map[string]EngineCapabilities {
	r.mu.RLock()
	defer r.mu.RUnlock()
	capabilities := make(map[string]EngineCapabilities)
	for name, adapter := range r.adapters {
		capabilities[name] = adapter.Capabilities()
	}
	return capabilities
}

// GetQuotaStatus returns quota status for all registered adapters. Adapters
// without credentials return their local unauthenticated status without a
// remote request. An adapter whose remote lookup fails is still reported, with
// BalanceKnown=false and the reason in Error: dropping it silently would make
// "查不到" look like "没问题" in the aggregate response.
func (r *EngineRegistry) GetQuotaStatus(ctx context.Context) map[string]*QuotaStatus {
	status := make(map[string]*QuotaStatus)
	for _, name := range r.ListAdapters() {
		quota, err := r.GetQuotaStatusFor(ctx, name)
		if err != nil {
			if errors.Is(err, ErrAdapterNotFound) {
				continue
			}
			status[name] = &QuotaStatus{
				Engine:        name,
				LastCheckTime: time.Now(),
				Error:         err.Error(),
			}
			continue
		}
		status[name] = quota
	}
	return status
}

// GetQuotaStatusFor returns the quota status for one registered adapter.
// ErrAdapterNotFound is reserved for an absent adapter; remote quota errors
// are returned unchanged so callers can report them separately.
func (r *EngineRegistry) GetQuotaStatusFor(ctx context.Context, name string) (*QuotaStatus, error) {
	adapter, err := r.GetAdapter(name)
	if err != nil {
		return nil, err
	}
	quota, err := adapter.GetQuota(ctx)
	if err != nil {
		return nil, err
	}
	if quota == nil {
		return nil, errors.New("engine returned nil quota status")
	}
	if quota.Engine == "" {
		quota.Engine = name
	}
	return quota, nil
}

// SetProxyAll configures the given proxy on every registered adapter.
// An empty proxyURL is forwarded as-is; each adapter treats "" as a no-op.
func (r *EngineRegistry) SetProxyAll(proxyURL string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, adapter := range r.adapters {
		adapter.SetProxy(proxyURL)
	}
}
