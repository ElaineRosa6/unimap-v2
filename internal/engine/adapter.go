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
	// CredentialID names the pool slot that actually served this call. It is
	// empty when the adapter is used directly (no pool). A caller that records
	// consumption or errors must attribute them to this id: after a key switch,
	// "which key paid for this" is not the same question as "which engine ran".
	CredentialID string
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
// docs/archive/REAL_ENGINE_VERIFICATION_20260801.md). Anything else — including the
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

// syntaxProvenanceQuake 是七台里唯一真正逐条回跑过的。2026-10-12 用真实 Key 把
// 三条示例和四处写法争议全跑了一遍，结论写进 QuerySyntaxInfo 本身；这里只记来源
// 与边界：回跑用的是单次 size=1 的探测，没有翻页、没有跨账号对照，所以"语法被
// 接受"是实测，"返回的字段一定在"仍要看 include 清单。
const syntaxProvenanceQuake = `这张表 2026-10-12 用真实 Key 逐条回跑过：三条示例查询上游全部返回 code 0，四处写法争议（&& 与 AND、|| 与 OR、数值加引号、等号写法）都比对过命中总数后定稿。回跑用 size=1 的探测请求，没有验翻页与字段完整性。查询报语法错时先怀疑这张表，不要当成"这个目标没有资产"：退成"单条件 + 双引号"再试一次，仍不行以上游帮助页为准。`

// syntaxProvenanceUnreachable 是钥匙在手里但上游不让用的那几台：fofa 额度耗尽、
// hunter 账号无 API 权限、zoomeye 积分不足、daydaymap 的 Key 被上游判为无效。
// 四台的措辞不一样，是因为卡住的原因不一样——调用方该做的事也不同（换档位、
// 充值、换 Key），所以不能压成一句"未验证"。
const syntaxProvenanceUnreachable = `这张表誊写自 unimap 仓库 2026-08-10 版《网络空间测绘平台_查询语法及API文档》与同仓库 docs/SEARCH_ENGINE_SYNTAX.md，未用真实账号回跑验证。查询报语法错时先怀疑这张表，不要当成"这个目标没有资产"：退成"单条件 + 双引号"再试一次，仍不行以上游帮助页为准。`

// syntaxProvenanceFofa 在共用说明后补一句实测到的卡点：2026-10-12 用配置里这把
// Key 发过一次查询，上游回的是额度耗尽，所以这一轮仍然没验证成。
const syntaxProvenanceFofa = syntaxProvenanceUnreachable + `2026-10-12 用配置里这把 Key 试过一次，上游返回额度耗尽（quota exhausted），这一轮因此没验证成。`

// syntaxProvenanceHunter 是 Hunter 的来源说明：誊写未验证，且 2026-10-12 实测拿到
// 了比"文档说要登录"更硬的结论——这把账号根本没有 API 访问权限，要升级付费账号。
const syntaxProvenanceHunter = syntaxProvenanceUnreachable + `2026-10-12 用配置里这把 Key 试过一次，上游返回 HTTP 400「账号无 API 访问权限，需升级为付费账号」——不是语法问题，是账号档位；换成有 API 权限的账号后才能验证。`

// syntaxProvenanceZoomEye 的来源说明：誊写未验证，2026-10-12 实测卡在积分不足。
const syntaxProvenanceZoomEye = syntaxProvenanceUnreachable + `2026-10-12 用配置里这把 Key 试过一次，上游返回 HTTP 402 credits_insufficient，这一轮因此没验证成。`

// syntaxProvenanceDayDayMap 的来源说明：2026-09-19 曾经用真实 Key 验证过一条查询，
// 但 2026-10-12 用同一份配置里的 Key 再跑，上游返回「请检查 api-key 是否正确」——
// 那把 Key 已经失效。所以"曾经验证过"不能当成"现在验证过"，两者都要写。
const syntaxProvenanceDayDayMap = `这张表 2026-09-19 用真实 Key 实测过（ip="8.8.8.8" 返回 3 条资产、total=13031），"= 是模糊匹配、== 才精确匹配单个 IP"就是那条实测结论。但 2026-10-12 用同一份配置里的 Key 再跑，上游返回「请检查 api-key 是否正确」——那把 Key 已失效，所以现在的状态是"曾经验证过、当前钥匙不可用"，不是"已验证"。查询报语法错时先怀疑这张表，不要当成"这个目标没有资产"：退成"单条件 + 双引号"再试一次，仍不行以上游文档为准。`

// syntaxProvenanceCensys 是 Censys 的来源说明：按 IP 查主机这条路 2026-09-19 用
// 真实 PAT 实测过，但搜索端点那一侧至今没有真实报文——两者不能混成一句"验证过"，
// 否则调用方会把一条按文档推断的解析路径当成既成事实。2026-10-12 用真实 PAT 又
// 跑了一次，拿到的是 Free 档 403，与文档记载的档位行为一致：这条错误路径本身
// 算是验证过了，搜索路径仍然没有。
const syntaxProvenanceCensys = `这张表按官方 CenQL 文档与 v1 适配器誊写。按 IP 查主机这条路 2026-09-19 用真实 PAT 实测过（Lookup 8.8.8.8 返回 5 条资产）；2026-10-12 再用真实 PAT 跑搜索，上游返回 Free 档 403（search is unavailable ... requires an organization ID），与档位探测的预期一致——这条错误路径验证过了，但搜索端点本身的解析路径与翻页用的 page_token 仍没有真实报文，是按文档推断的。查询报语法错或返回空时先怀疑这张表，不要当成"这个目标没有资产"：退成"单条件 + 双引号"再试一次，仍不行以上游帮助页为准。`

// syntaxProvenanceShodan 是 Shodan 的来源说明：誊写未验证，且本机没有这把 Key，
// 连"试一次"都做不到。
const syntaxProvenanceShodan = syntaxProvenanceUnreachable + `2026-10-12 想试一次，但本机配置里没有这把 Key，连请求都发不出去。`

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
	// Provenance 说明这张表是怎么来的、有多可信、错了该怎么办。
	//
	// 它和 Notes 分开是有意的：Notes 讲"这台引擎的语法陷阱"，Provenance 讲
	// "这些语法描述本身是怎么得到的"。调用方（尤其是 LLM）需要后者才能判断
	// 一次语法错误是该改写法还是该怀疑表——没有它，誊写来的表和实测出来的表
	// 在返回值里长得一模一样，而两者的可信度差得很远。
	//
	// 口径沿用本项目其它地方对"不确定"的处理：语法错误不能被读成"这个域名
	// 没有资产"，两者在返回值层面必须能分开。
	Provenance string `json:"provenance"`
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
	BalanceKnown  bool      `json:"balance_known"`
	LastCheckTime time.Time `json:"last_check_time"`
	ExpiresAt     time.Time `json:"expires_at"`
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

// SetHTTPOptions 把 system.* 里的 HTTP 选项下发给每一台已注册的适配器。和
// SetProxyAll 一样，它遍历的是"当前注册的是什么"，所以凭据变化后重建的适配器
// 需要装配方再调用一次。未实现 HTTPOptionsApplier 的适配器被跳过：那是它们的
// 权利，不是错误。
//
// 这里下发的只有进程级选项（UA、重试次数）。每台引擎自己的超时不走这条路：它是
// 每引擎一个值，由装配方在构造适配器时按引擎名设置，见 ConfigureResty。
func (r *EngineRegistry) SetHTTPOptions(opts HTTPOptions) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, adapter := range r.adapters {
		ApplyHTTPOptions(adapter, opts)
	}
}
