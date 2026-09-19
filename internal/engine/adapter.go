package engine

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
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

// SearchSource 命名一次查询实际走的是哪一类通道，与 AuthMethod 分成两个词是
// 有意的：AuthMethod 说的是"这条通道怎么认证"，Source 说的是"结果是从哪条路
// 回来的"。同一把 API Key 的池子轮换不改变 Source，而 API 通道整体失败后改用
// 浏览器登录态，Source 会从 api 变成 browser——这正是调用方需要看到的那件事。
const (
	// SourceAPI 是引擎的官方 API 通道（api_key 认证）。
	SourceAPI = "api"
	// SourceBrowser 是已登录的浏览器会话（Cookie 认证），既可以作为唯一配置的
	// 通道，也可以作为 API 通道出现凭据级失败后的回退通道。
	SourceBrowser = "browser"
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

// SearchOptions contains search execution options. Two limits that look alike
// are kept apart on purpose:
//
//   - PageSize is the upstream page width: the size/pagesize/limit parameter
//     sent to the engine. Adapters must use it (clamped to the engine's own
//     limit) and must not substitute MaxAssets for it.
//   - MaxAssets is the caller's budget for the whole logical query. A call
//     never fetches more than one page, so the effective page width is
//     min(PageSize, MaxAssets) when MaxAssets is positive: paying the upstream
//     for assets the caller will discard helps nobody. The budget also caps the
//     final merged asset list.
//
// Page is the 1-based upstream page. Every engine in this repository exposes
// continuation as a page number, and no path silently walks past the page it
// was asked for.
type SearchOptions struct {
	MaxAssets int
	Page      int
	PageSize  int
}

// EffectivePage returns the 1-based upstream page to request. An unset value
// means the first page, never a zero offset.
func (o SearchOptions) EffectivePage() int {
	if o.Page <= 0 {
		return 1
	}
	return o.Page
}

// EffectivePageSize returns the upstream page width to request. fallback is
// used when the caller asked for none and limit is the engine's own maximum.
// MaxAssets, when positive, bounds the width so one page never fetches more
// than the caller is willing to keep.
func (o SearchOptions) EffectivePageSize(fallback, limit int) int {
	size := o.PageSize
	if size <= 0 {
		size = fallback
	}
	if o.MaxAssets > 0 && size > o.MaxAssets {
		size = o.MaxAssets
	}
	if limit > 0 && size > limit {
		size = limit
	}
	if size < 1 {
		size = 1
	}
	return size
}

// Stop reason values for Pagination.StopReason.
const (
	// StopReasonComplete means the upstream match set ended inside this page.
	StopReasonComplete = "complete"
	// StopReasonPageLimit means more matches exist and this call fetched only
	// the page it was asked for: the default on every query path, none of which
	// auto-paginates.
	StopReasonPageLimit = "page_limit"
	// StopReasonUnknown means the upstream reported no total, so whether
	// anything was left behind is unknown rather than known-complete.
	StopReasonUnknown = "unknown"
)

// Pagination records how much of the upstream result set one search call saw.
// "Zero" and "unknown" are different claims: a total of 0 means "no matches"
// only when UpstreamTotalKnown is true, and completeness is decidable only when
// HasMoreKnown is true. Truncated is left false while completeness is unknown
// rather than claiming the result set was complete.
type Pagination struct {
	Page               int    `json:"page"`
	PageSize           int    `json:"page_size"`
	ReturnedCount      int    `json:"returned_count"`
	UpstreamTotal      int    `json:"upstream_total"`
	UpstreamTotalKnown bool   `json:"upstream_total_known"`
	HasMore            bool   `json:"has_more"`
	HasMoreKnown       bool   `json:"has_more_known"`
	Truncated          bool   `json:"truncated"`
	StopReason         string `json:"stop_reason"`
}

// SearchResult is the unified search result structure
type SearchResult struct {
	Assets     []*model.Asset
	Pagination Pagination
	Stats      *SearchStats
	Cost       SearchCost
	Error      string
	// Source 是这条结果实际来自哪类通道：SourceAPI 或 SourceBrowser。适配器
	// 不必逐个返回点去填它——它由 Stats.Channel 解析而来（见 ResolveSource），
	// 通道名只有一处来源。空值表示"不知道"，不等于 "api"。
	Source string `json:"source,omitempty"`
	// Degraded 表示这条结果来自回退通道：主通道出现了凭据级失败，浏览器会话
	// 顶上了。它和"一开始就只有浏览器会话"是两件事，调用方不该混在一起看。
	Degraded bool `json:"degraded,omitempty"`
	// DegradedReason 原样保留主通道那次失败，让"为什么这条结果走的是浏览器
	// 会话"可复核，而不是只留一个布尔标记。
	DegradedReason string `json:"degraded_reason,omitempty"`
	// CredentialID names the pool slot that actually served this call. It is
	// empty when the adapter is used directly (no pool). A caller that records
	// consumption or errors must attribute them to this id: after a key switch,
	// "which key paid for this" is not the same question as "which engine ran".
	CredentialID string
}

// ResolveSource 返回这条结果来自哪类通道。显式设过 Source 就照它报，否则按
// 适配器写下的 Stats.Channel 换算：cookie 是机制名，对外统一报 browser。
func (r *SearchResult) ResolveSource() string {
	if r == nil {
		return ""
	}
	if r.Source != "" {
		return r.Source
	}
	if r.Stats == nil {
		return ""
	}
	switch r.Stats.Channel {
	case "api":
		return SourceAPI
	case "cookie", "browser":
		return SourceBrowser
	default:
		return ""
	}
}

// SearchCost is what this repository knows about what one search call
// consumed. The zero value is the default and it means "unknown", not
// "free": four of the five engines say nothing about consumption on the
// search response, and the configured CostModel is a price table for display
// (see get_engine_info), so a number computed from it would be a local guess
// dressed up as a receipt. Known is set only when an adapter parsed counters
// the upstream itself sent.
type SearchCost struct {
	Known bool `json:"known"`
	// UpstreamReport copies the upstream's own counters verbatim, keyed by the
	// upstream's field names (Hunter sends consume_quota / rest_quota). What they
	// mean is whatever the upstream means by them: this code neither reinterprets
	// them as money nor presents them as a bill.
	UpstreamReport map[string]float64 `json:"upstream_report,omitempty"`
	// Source names the response the counters came from, so a reader can audit
	// them. Empty while Known is false.
	Source string `json:"source,omitempty"`
}

// parseUpstreamNumber accepts the two shapes these engines use for the counters
// they report: a JSON number and a decimal string. Hunter's consume_quota /
// rest_quota are documented as accepting both (see
// docs/REAL_ENGINE_VERIFICATION_20260801.md). Anything else — including the
// nested objects this repository has no verified sample of — reports "not
// understood" instead of a guessed number.
func parseUpstreamNumber(raw json.RawMessage) (float64, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return 0, false
	}
	var number float64
	if err := json.Unmarshal([]byte(text), &number); err == nil {
		return number, true
	}
	var quoted string
	if err := json.Unmarshal([]byte(text), &quoted); err != nil {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(quoted), 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

// FinishPagination derives ReturnedCount, HasMore, Truncated and StopReason
// from the page the adapter actually requested and the upstream total it
// actually saw. Adapters call it so all five engines report completeness the
// same way instead of each inventing its own claim.
func (r *SearchResult) FinishPagination() {
	if r == nil {
		return
	}
	p := &r.Pagination
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 {
		p.PageSize = 1
	}
	p.ReturnedCount = len(r.Assets)
	if !p.UpstreamTotalKnown {
		// No total means "do not know", not "nothing left".
		p.HasMore = false
		p.HasMoreKnown = false
		p.Truncated = false
		p.StopReason = StopReasonUnknown
		return
	}
	p.HasMoreKnown = true
	seen := (p.Page-1)*p.PageSize + p.ReturnedCount
	p.HasMore = seen < p.UpstreamTotal
	p.Truncated = p.HasMore
	if p.HasMore {
		p.StopReason = StopReasonPageLimit
		return
	}
	p.StopReason = StopReasonComplete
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
	// PrecisionTiers 回答"语法写对之后，结果还有多少噪声"。语法说明告诉你
	// 怎么写，分级说明这种写法值不值得信：同一个引擎里 domain: 和裸词搜索的
	// 误报率能差两个数量级，把两者当成同等证据会直接产出错误结论。
	PrecisionTiers []PrecisionTier `json:"precision_tiers,omitempty"`
}

// PrecisionTier 是"一种查询写法返回的结果有多可信"的分级。
type PrecisionTier struct {
	// Tier 是 high / medium / low 三档之一。
	Tier string `json:"tier"`
	// Fields 是落在这一档的字段或写法，用引擎自己的名字。
	Fields []string `json:"fields"`
	// Note 说明这一档的证据来源和已知会失效的场景。
	Note string `json:"note"`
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
	// version counts adapter (re)registrations. Replacing an adapter is how
	// credentials and the auth channel change, so callers that cache results
	// keyed by data permissions fold this in: a result produced under one
	// credential set must not be served after that set changed.
	version uint64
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
	r.version++
}

// Version returns the current adapter generation. It changes whenever an
// adapter is registered or replaced, which is the moment credentials, their
// permissions, or the auth channel may have changed.
func (r *EngineRegistry) Version() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.version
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
