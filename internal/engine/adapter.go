package engine

import (
	"context"
	"time"

	"github.com/unimap-icp-hunter/project/internal/model"
)

// EngineMeta contains engine metadata
type EngineMeta struct {
	Name        string         `yaml:"name"`
	Type        EngineType     `yaml:"type"`
	AuthMethod  AuthMethod     `yaml:"auth_method"`
	QuerySyntax string         `yaml:"query_syntax"`
	RateLimit   RateLimitConfig `yaml:"rate_limit"`
	CostModel   CostModel      `yaml:"cost_model"`
	ResultFields []FieldMapping `yaml:"result_fields"`
	Enabled     bool           `yaml:"enabled"`
}

// EngineType represents the engine type
type EngineType string

const (
	EngineTypeAPI    EngineType = "api"
	EngineTypeBrowser EngineType = "browser"
	EngineTypeBoth   EngineType = "both"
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
	QPS         int `yaml:"qps"`
	RequestsPerMinute int `yaml:"requests_per_minute"`
	RequestsPerDay  int `yaml:"requests_per_day"`
}

// CostModel contains pricing/cost information
type CostModel struct {
	CostPerQuery  float64 `yaml:"cost_per_query"`
	CostPerAsset  float64 `yaml:"cost_per_asset"`
	FreeQuota     int     `yaml:"free_quota"`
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

	// Authenticate initializes authentication for the engine
	Authenticate(ctx context.Context) error

	// Search executes a search query
	Search(ctx context.Context, req *model.SearchRequest) (*model.SearchResult, error)

	// GetSearchURL returns the web search URL for a query
	GetSearchURL(req *model.SearchRequest) string

	// ParseResult parses raw engine response into unified assets
	ParseResult(raw interface{}) ([]*model.Asset, error)

	// GetQuota returns current quota/balance information
	GetQuota(ctx context.Context) (*QuotaStatus, error)

	// IsAuthenticated checks if the engine is currently authenticated
	IsAuthenticated() bool
}

// QuotaStatus contains quota/balance information
type QuotaStatus struct {
	Engine      string    `json:"engine"`
	HasAPIKey   bool      `json:"has_api_key"`
	APIKeyBalance float64 `json:"api_key_balance"`
	IsBrowserLogged bool  `json:"is_browser_logged"`
	LastCheckTime time.Time `json:"last_check_time"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// EngineRegistry manages engine adapter registration
type EngineRegistry struct {
	adapters map[string]EngineAdapter
	plugins  map[string]*PluginConfig
}

// PluginConfig contains dynamic plugin configuration
type PluginConfig struct {
	Name   string            `yaml:"name"`
	Path   string            `yaml:"path"`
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
	r.adapters[name] = adapter
}

// LoadPlugin loads a plugin from configuration
func (r *EngineRegistry) LoadPlugin(config PluginConfig) error {
	r.plugins[config.Name] = &config
	return nil
}

// GetAdapter returns an engine adapter by name
func (r *EngineRegistry) GetAdapter(name string) (EngineAdapter, error) {
	adapter, exists := r.adapters[name]
	if !exists {
		return nil, ErrAdapterNotFound
	}
	return adapter, nil
}

// ListAdapters returns all registered adapter names
func (r *EngineRegistry) ListAdapters() []string {
	names := make([]string, 0, len(r.adapters))
	for name := range r.adapters {
		names = append(names, name)
	}
	return names
}

// HasAdapter checks if an adapter exists
func (r *EngineRegistry) HasAdapter(name string) bool {
	_, exists := r.adapters[name]
	return exists
}
