package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

const (
	// DefaultQueryCacheTTL is the default TTL for cached query results.
	DefaultQueryCacheTTL = 5 * time.Minute
	// MaxQueryCacheEntries is the maximum number of cached entries before eviction.
	MaxQueryCacheEntries = 200
)

// QueryResponse is the result of a multi-engine query execution.
type QueryResponse struct {
	Assets              []model.UnifiedAsset                   `json:"assets"`
	TotalCount          int                                    `json:"total_count"`
	EngineStats         map[string]int                         `json:"engine_stats"`
	DetailedEngineStats map[string]*executor.EngineResultStats `json:"detailed_engine_stats,omitempty"`
	Stats               *processor.ExecuteStats                `json:"stats,omitempty"`
	Errors              []string                               `json:"errors,omitempty"`
	// KeywordConfidence 只对模糊关键词查询（正文/裸词）给出，按引擎分别计算：
	// 这类查询的误报率实测 70%–99%，把结果直接当资产用是错的。nil 表示这次没有
	// 模糊查询，不是"判定为低置信度"。
	KeywordConfidence map[string]*processor.KeywordConfidence `json:"keyword_confidence,omitempty"`
	// Outcome is how the run ended: succeeded (including zero matches),
	// partial (some engines answered, some did not), failed (none answered),
	// canceled or timed_out. REST, Skill, MCP and the task manager report this
	// same value, so a run cannot look successful on one transport and failed
	// on another. It is not the Go error: per-engine failures keep the call
	// successful and appear in Errors plus the per-engine sources.
	Outcome         executor.Outcome            `json:"outcome"`
	Cached          bool                        `json:"cached"`
	ProcessedAssets []*processor.ProcessedAsset `json:"-"`
}

// QueryRequest is the application-layer contract shared by API, Skill and CLI.
type QueryRequest struct {
	Queries  map[string]string
	PageSize int
	// Page is the upstream page to fetch for every engine; zero means page 1.
	Page           int
	Mode           executor.QueryMode
	MaxAssets      int
	VerifyAlive    bool
	MinReliability processor.ReliabilityLevel
}

// RoutePlan describes a query without contacting a remote engine.
type RoutePlan struct {
	Mode        executor.QueryMode `json:"mode"`
	PageSize    int                `json:"page_size"`
	Page        int                `json:"page"`
	MaxAssets   int                `json:"max_assets"`
	VerifyAlive bool               `json:"verify_alive"`
	Engines     []EnginePlan       `json:"engines"`
}

// EnginePlan is the local routing decision for one engine.
type EnginePlan struct {
	Engine        string            `json:"engine"`
	Enabled       bool              `json:"enabled"`
	Authenticated bool              `json:"authenticated"`
	AuthChannel   engine.AuthMethod `json:"auth_channel"`
	Query         string            `json:"query"`
	Reason        string            `json:"reason"`
}

// queryCacheEntry holds a cached query result with expiry.
type queryCacheEntry struct {
	response  *QueryResponse
	expiresAt time.Time
}

// V2QueryService provides native query execution without UQL translation.
type V2QueryService struct {
	engineRegistry *engine.EngineRegistry
	executor       *executor.Executor

	// Query result cache: avoids consuming quota for repeated identical queries.
	cacheMu     sync.RWMutex
	cache       map[string]*queryCacheEntry
	cacheTTL    time.Duration
	resultStore ResultStore
}

// SetResultStore enables durable snapshots of executed (non-cached) queries.
func (s *V2QueryService) SetResultStore(store ResultStore) {
	s.resultStore = store
}

// NewV2QueryService creates a new V2 query service.
func NewV2QueryService(engineRegistry *engine.EngineRegistry) *V2QueryService {
	proc := processor.NewResultProcessor()
	return &V2QueryService{
		engineRegistry: engineRegistry,
		executor:       executor.NewExecutor(engineRegistry, proc),
		cache:          make(map[string]*queryCacheEntry),
		cacheTTL:       DefaultQueryCacheTTL,
	}
}

// Executor returns the single execution pipeline owned by the application facade.
func (s *V2QueryService) Executor() *executor.Executor { return s.executor }

// SetPDTools enables aggressive-mode enrichment on the shared executor.
func (s *V2QueryService) SetPDTools(manager *pdtools.Manager) { s.executor.SetPDTools(manager) }

// SetCacheTTL overrides the default query cache TTL.
func (s *V2QueryService) SetCacheTTL(ttl time.Duration) {
	s.cacheTTL = ttl
}

// queryCacheKey builds a deterministic cache key from everything that changes
// what a query returns: the engine-native queries, the paging request, the
// execution options, and the registry version. The version is in the key
// because registering an adapter is how credentials and the auth channel
// change — a cached result fetched under one credential set must never be
// served after the credentials or their data permissions changed.
func (s *V2QueryService) queryCacheKey(req QueryRequest) string {
	keys := make([]string, 0, len(req.Queries))
	for k := range req.Queries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s;", k, req.Queries[k])
	}
	fmt.Fprintf(h, "ps=%d;page=%d;mode=%s;max=%d;verify=%t;reliability=%d;ns=%d", req.PageSize, req.Page, req.Mode, req.MaxAssets, req.VerifyAlive, req.MinReliability, s.engineRegistry.Version())
	return fmt.Sprintf("%x", h.Sum(nil))[:16]
}

func (s *V2QueryService) getCached(key string) (*QueryResponse, bool) {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	entry, ok := s.cache[key]
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	response := cloneQueryResponse(entry.response)
	response.Cached = true
	return response, true
}

func (s *V2QueryService) putCached(key string, resp *QueryResponse) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if len(s.cache) >= MaxQueryCacheEntries {
		s.cache = make(map[string]*queryCacheEntry)
	}
	s.cache[key] = &queryCacheEntry{
		response:  cloneQueryResponse(resp),
		expiresAt: time.Now().Add(s.cacheTTL),
	}
}

// ExecuteNativeQuery executes queries using engine-native syntax.
// Results are cached for a short TTL to avoid consuming quota on repeated identical queries.
func (s *V2QueryService) ExecuteNativeQuery(ctx context.Context, queries map[string]string, pageSize int) (*QueryResponse, error) {
	return s.Execute(ctx, QueryRequest{Queries: queries, PageSize: pageSize, Mode: executor.ModePassive})
}

func cloneQueryResponse(source *QueryResponse) *QueryResponse {
	if source == nil {
		return nil
	}
	clone := *source
	clone.Assets = make([]model.UnifiedAsset, len(source.Assets))
	for i := range source.Assets {
		clone.Assets[i] = cloneUnifiedAsset(source.Assets[i])
	}
	clone.Errors = append([]string(nil), source.Errors...)
	if source.KeywordConfidence != nil {
		clone.KeywordConfidence = make(map[string]*processor.KeywordConfidence, len(source.KeywordConfidence))
		for name, assessment := range source.KeywordConfidence {
			if assessment == nil {
				clone.KeywordConfidence[name] = nil
				continue
			}
			copied := *assessment
			clone.KeywordConfidence[name] = &copied
		}
	}
	clone.ProcessedAssets = make([]*processor.ProcessedAsset, len(source.ProcessedAssets))
	for i, asset := range source.ProcessedAssets {
		clone.ProcessedAssets[i] = cloneProcessedAsset(asset)
	}
	if source.Stats != nil {
		stats := *source.Stats
		clone.Stats = &stats
	}
	clone.EngineStats = make(map[string]int, len(source.EngineStats))
	for name, count := range source.EngineStats {
		clone.EngineStats[name] = count
	}
	clone.DetailedEngineStats = make(map[string]*executor.EngineResultStats, len(source.DetailedEngineStats))
	for name, stats := range source.DetailedEngineStats {
		if stats == nil {
			clone.DetailedEngineStats[name] = nil
			continue
		}
		statsClone := *stats
		clone.DetailedEngineStats[name] = &statsClone
	}
	return &clone
}

func cloneUnifiedAsset(source model.UnifiedAsset) model.UnifiedAsset {
	clone := source
	if source.Headers != nil {
		clone.Headers = make(map[string]string, len(source.Headers))
		for key, value := range source.Headers {
			clone.Headers[key] = value
		}
	}
	if source.Extra != nil {
		clone.Extra = make(map[string]interface{}, len(source.Extra))
		for key, value := range source.Extra {
			clone.Extra[key] = value
		}
	}
	return clone
}

func cloneProcessedAsset(source *processor.ProcessedAsset) *processor.ProcessedAsset {
	if source == nil {
		return nil
	}
	clone := *source
	if source.UnifiedAsset != nil {
		asset := cloneUnifiedAsset(*source.UnifiedAsset)
		clone.UnifiedAsset = &asset
	}
	clone.Sources = append([]string(nil), source.Sources...)
	if source.Verification != nil {
		verification := *source.Verification
		clone.Verification = &verification
	}
	if source.Annotations != nil {
		annotations := *source.Annotations
		annotations.RiskFactors = append([]string(nil), source.Annotations.RiskFactors...)
		annotations.Tags = append([]string(nil), source.Annotations.Tags...)
		if source.Annotations.Geo != nil {
			geo := *source.Annotations.Geo
			annotations.Geo = &geo
		}
		clone.Annotations = &annotations
	}
	return &clone
}

// Execute runs the shared Executor pipeline and applies caching and persistence once.
func (s *V2QueryService) Execute(ctx context.Context, req QueryRequest) (*QueryResponse, error) {
	if len(req.Queries) == 0 {
		return nil, fmt.Errorf("at least one engine query must be specified")
	}
	if req.PageSize <= 0 {
		req.PageSize = 50
	}
	if req.Mode == "" {
		req.Mode = executor.ModePassive
	}
	if req.Page <= 0 {
		req.Page = 1
	}

	key := s.queryCacheKey(req)
	if cached, ok := s.getCached(key); ok {
		return cached, nil
	}

	engineNames := make([]string, 0, len(req.Queries))
	for name := range req.Queries {
		engineNames = append(engineNames, name)
	}
	sort.Strings(engineNames)
	queries := make([]executor.EngineQuery, 0, len(engineNames))
	for _, name := range engineNames {
		queries = append(queries, executor.EngineQuery{Engine: name, Query: req.Queries[name]})
	}

	execResp, err := s.executor.Execute(ctx, &executor.ExecuteRequest{
		Queries: queries, Mode: req.Mode, PageSize: req.PageSize, MaxAssets: req.MaxAssets, Page: req.Page,
		VerifyAlive: req.VerifyAlive, MinReliability: req.MinReliability,
	})
	if err != nil {
		return nil, err
	}
	assets := make([]model.UnifiedAsset, 0, len(execResp.Assets))
	for _, asset := range execResp.Assets {
		assets = append(assets, *asset.UnifiedAsset)
	}
	engineStats := make(map[string]int, len(execResp.EngineStats))
	for name, stats := range execResp.EngineStats {
		engineStats[name] = stats.TotalAssets
	}

	resp := &QueryResponse{
		Assets: assets, TotalCount: len(assets), EngineStats: engineStats,
		DetailedEngineStats: execResp.EngineStats, Stats: execResp.Stats,
		Errors: execResp.Errors, ProcessedAssets: execResp.Assets,
		KeywordConfidence: execResp.KeywordConfidence,
		Outcome:           execResp.Outcome,
	}
	if s.resultStore != nil {
		queriesCopy := make(map[string]string, len(req.Queries))
		for name, query := range req.Queries {
			queriesCopy[name] = query
		}
		if err := s.resultStore.Save(ctx, &PersistedQuery{CreatedAt: time.Now().UTC(), Queries: queriesCopy, PageSize: req.PageSize, Page: req.Page, Response: resp}); err != nil {
			resp.Errors = append(resp.Errors, fmt.Sprintf("result persistence failed: %v", err))
		}
	}

	// Cache successful results, including empty result sets, to avoid repeated quota use.
	if len(execResp.Errors) == 0 {
		s.putCached(key, resp)
	}

	// Always return a deep copy so callers cannot mutate the cached graph
	// (or the executor's ProcessedAsset pointers) through the response.
	return cloneQueryResponse(resp), nil
}

// Preview returns the deterministic local execution plan without authentication,
// quota, or search network calls.
func (s *V2QueryService) Preview(req QueryRequest) RoutePlan {
	if req.PageSize <= 0 {
		req.PageSize = 50
	}
	if req.Mode == "" {
		req.Mode = executor.ModePassive
	}
	if req.Page <= 0 {
		req.Page = 1
	}
	names := make([]string, 0, len(req.Queries))
	for name := range req.Queries {
		names = append(names, name)
	}
	sort.Strings(names)
	if req.Mode == executor.ModeStealth && len(names) > 1 {
		names = names[:1]
	}
	plan := RoutePlan{Mode: req.Mode, PageSize: req.PageSize, Page: req.Page, MaxAssets: req.MaxAssets, VerifyAlive: req.VerifyAlive}
	for _, name := range names {
		item := EnginePlan{Engine: name, Query: req.Queries[name], Reason: "engine-native query selected by caller"}
		if adapter, err := s.engineRegistry.GetAdapter(name); err == nil {
			meta := adapter.Meta()
			item.Enabled = meta.Enabled
			item.Authenticated = adapter.IsAuthenticated()
			item.AuthChannel = meta.AuthMethod
		} else {
			item.Reason = "engine is not registered"
		}
		plan.Engines = append(plan.Engines, item)
	}
	return plan
}

// GetAvailableEngines returns list of available engines.
func (s *V2QueryService) GetAvailableEngines() []string {
	return s.engineRegistry.ListAdapters()
}

// GetEngineCapabilities returns capabilities for a specific engine.
func (s *V2QueryService) GetEngineCapabilities(engineName string) (*engine.EngineCapabilities, error) {
	adapter, err := s.engineRegistry.GetAdapter(engineName)
	if err != nil {
		return nil, err
	}
	capabilities := adapter.Capabilities()
	return &capabilities, nil
}

// GetQuotaStatus returns quota status for all registered engines.
func (s *V2QueryService) GetQuotaStatus(ctx context.Context) map[string]*engine.QuotaStatus {
	return s.engineRegistry.GetQuotaStatus(ctx)
}

// GetQuotaStatusFor returns one engine's quota status and preserves the
// distinction between an absent adapter and a failed remote quota request.
func (s *V2QueryService) GetQuotaStatusFor(ctx context.Context, engineName string) (*engine.QuotaStatus, error) {
	return s.engineRegistry.GetQuotaStatusFor(ctx, engineName)
}
