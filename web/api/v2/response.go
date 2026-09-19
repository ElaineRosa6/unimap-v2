package v2

import (
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

type APIResponse struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   *APIError   `json:"error,omitempty"`
	Meta    *APIMeta    `json:"meta,omitempty"`
}

type APIError struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

type APIMeta struct {
	RequestID  string `json:"request_id,omitempty"`
	Timestamp  int64  `json:"timestamp,omitempty"`
	Page       int    `json:"page,omitempty"`
	PageSize   int    `json:"page_size,omitempty"`
	TotalCount int    `json:"total_count,omitempty"`
}

func NewSuccessResponse(data interface{}) APIResponse {
	return APIResponse{
		Success: true,
		Data:    data,
	}
}

func NewSuccessResponseWithMeta(data interface{}, meta *APIMeta) APIResponse {
	return APIResponse{
		Success: true,
		Data:    data,
		Meta:    meta,
	}
}

func NewErrorResponse(code, message string, details interface{}) APIResponse {
	return APIResponse{
		Success: false,
		Error: &APIError{
			Code:    code,
			Message: message,
			Details: details,
		},
	}
}

type QueryRequest struct {
	Query     string   `json:"query" binding:"required"`
	Engines   []string `json:"engines,omitempty"`
	MaxAssets int      `json:"max_assets,omitempty"`
	Page      int      `json:"page,omitempty"`
	PageSize  int      `json:"page_size,omitempty"`
}

type QueryResponse struct {
	Query       string          `json:"query"`
	Engines     []string        `json:"engines"`
	Assets      []AssetResponse `json:"assets"`
	TotalCount  int             `json:"total_count"`
	EngineStats map[string]int  `json:"engine_stats"`
	// SourceStats carries the per-engine pagination evidence (page, upstream
	// total, has_more, stop reason) that engine_stats reduces to a count.
	SourceStats map[string]*executor.EngineResultStats `json:"sources,omitempty"`
	// Outcome is the run-level verdict shared with /api/v2/search, the Skills
	// and MCP: succeeded / partial / failed / canceled / timed_out. Zero
	// matches is succeeded, and per-engine failures show up in errors and
	// sources without turning the whole call into an error.
	Outcome string   `json:"outcome"`
	Errors  []string `json:"errors,omitempty"`
}

type AssetResponse struct {
	ID          string                 `json:"id"`
	IP          string                 `json:"ip"`
	Port        int                    `json:"port"`
	Protocol    string                 `json:"protocol"`
	URL         string                 `json:"url,omitempty"`
	Host        string                 `json:"host,omitempty"`
	Title       string                 `json:"title,omitempty"`
	Server      string                 `json:"server,omitempty"`
	Banner      string                 `json:"banner,omitempty"`
	Source      string                 `json:"source"`
	CountryCode string                 `json:"country_code,omitempty"`
	Region      string                 `json:"region,omitempty"`
	City        string                 `json:"city,omitempty"`
	Extra       map[string]interface{} `json:"extra,omitempty"`
	Reliability string                 `json:"reliability"`
	SourceCount int                    `json:"source_count"`
	Sources     []string               `json:"sources,omitempty"`
	// Hosts carries the extra hostnames of a shared endpoint (one IP:port
	// serving several vhosts) with the engines that reported each, exactly as
	// /api/v2/search does. It is absent when the endpoint has a single hostname.
	Hosts        []processor.HostEvidence `json:"hosts,omitempty"`
	Verified     bool                     `json:"verified"`
	Verification *model.Verification      `json:"verification,omitempty"`
	Annotations  *model.Annotation        `json:"annotations,omitempty"`
}

type QuotaResponse struct {
	Engine        string  `json:"engine"`
	HasAPIKey     bool    `json:"has_api_key"`
	APIKeyBalance float64 `json:"api_key_balance,omitempty"`
	// BalanceKnown 为 false 时 api_key_balance 只是零值，不代表额度耗尽；
	// 此时 error 说明这次为什么没查到。
	BalanceKnown    bool   `json:"balance_known"`
	IsBrowserLogged bool   `json:"is_browser_logged"`
	LastCheckTime   int64  `json:"last_check_time,omitempty"`
	ExpiresAt       int64  `json:"expires_at,omitempty"`
	Error           string `json:"error,omitempty"`
}

type HealthResponse struct {
	Status     string                 `json:"status"`
	Version    string                 `json:"version"`
	Uptime     int64                  `json:"uptime"`
	Components map[string]bool        `json:"components"`
	Details    map[string]interface{} `json:"details,omitempty"`
}

// SearchQueryRequest represents a single engine query in search request
type SearchQueryRequest struct {
	Engine string `json:"engine"`
	Query  string `json:"query"`
}

// SearchResponse represents the response from /search endpoint
type SearchResponse struct {
	Assets      []ProcessedAssetResponse               `json:"assets"`
	Stats       *processor.ExecuteStats                `json:"stats"`
	EngineStats map[string]*executor.EngineResultStats `json:"engine_stats"`
	// KeywordConfidence carries the per-engine verdict for fuzzy keyword queries
	// (body/bare word). Its absence means "no fuzzy query ran", not "low
	// confidence"; field queries are covered by precision_tiers instead.
	KeywordConfidence map[string]*processor.KeywordConfidence `json:"keyword_confidence,omitempty"`
	// Outcome uses the same vocabulary as /api/v2/query so one run cannot look
	// successful here and failed there.
	Outcome string   `json:"outcome"`
	Errors  []string `json:"errors,omitempty"`
}

// ProcessedAssetResponse represents an asset with reliability information
type ProcessedAssetResponse struct {
	IP       string   `json:"ip"`
	Port     int      `json:"port"`
	Protocol string   `json:"protocol"`
	URL      string   `json:"url,omitempty"`
	Host     string   `json:"host,omitempty"`
	Title    string   `json:"title,omitempty"`
	Server   string   `json:"server,omitempty"`
	Banner   string   `json:"banner,omitempty"`
	Source   string   `json:"source"`
	Sources  []string `json:"sources"`
	// Hosts carries the extra hostnames of a shared endpoint (one IP:port
	// serving several vhosts) with the engines that reported each. It is absent
	// when the endpoint has a single hostname.
	Hosts        []processor.HostEvidence `json:"hosts,omitempty"`
	CountryCode  string                   `json:"country_code,omitempty"`
	Region       string                   `json:"region,omitempty"`
	City         string                   `json:"city,omitempty"`
	Reliability  string                   `json:"reliability"`
	SourceCount  int                      `json:"source_count"`
	Verified     bool                     `json:"verified"`
	Verification *model.Verification      `json:"verification,omitempty"`
	Annotations  *model.Annotation        `json:"annotations,omitempty"`
	Extra        map[string]interface{}   `json:"extra,omitempty"`
}

// EngineCapabilityResponse represents engine capabilities
type EngineCapabilityResponse struct {
	Name            string                 `json:"name"`
	QuerySyntax     engine.QuerySyntaxInfo `json:"query_syntax"`
	SupportedFields []string               `json:"supported_fields"`
	Strengths       []string               `json:"strengths"`
	RateLimit       engine.RateLimitConfig `json:"rate_limit"`
	CostModel       engine.CostModel       `json:"cost_model"`
	// PrecisionTiers says how trustworthy a query shape is, which is a different
	// question from how to write it.
	PrecisionTiers []engine.PrecisionTier `json:"precision_tiers,omitempty"`
}

// VerifyAssetRequest represents an asset to verify
type VerifyAssetRequest struct {
	IP   string `json:"ip"`
	Port int    `json:"port"`
}

// VerifyResultResponse represents verification result for an asset
type VerifyResultResponse struct {
	IP             string    `json:"ip"`
	Port           int       `json:"port"`
	Verified       bool      `json:"verified"`
	Status         string    `json:"status"`
	Confidence     float64   `json:"confidence"`
	ResponseTimeMs int64     `json:"response_time_ms"`
	Service        string    `json:"service,omitempty"`
	Version        string    `json:"version,omitempty"`
	VerifiedAt     time.Time `json:"verified_at"`
}

// AuthStatusResponse represents authentication status for an engine
type AuthStatusResponse struct {
	Engine        string `json:"engine"`
	Authenticated bool   `json:"authenticated"`
	// Channels 逐条列出这台引擎的认证通道（api / browser）。只有同时持有两种
	// 通道的引擎才有内容：它要回答 IsAuthenticated 回答不了的问题——"没配这条
	// 通道"、"配了且能用"、"配了但登录态已失效"是三种不同的处境，而失效的
	// 浏览器登录态不会报错，只会持续返回空结果。
	Channels []engine.ChannelStatus `json:"channels,omitempty"`
}
