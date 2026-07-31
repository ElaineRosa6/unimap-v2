package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

const (
	// DefaultQueryCacheTTL is the default TTL for cached query results.
	DefaultQueryCacheTTL = 5 * time.Minute
	// MaxQueryCacheEntries is the maximum number of cached entries before eviction.
	MaxQueryCacheEntries = 200
)

// QueryResponse is the result of a multi-engine query execution.
type QueryResponse struct {
	Assets      []model.UnifiedAsset `json:"assets"`
	TotalCount  int                  `json:"total_count"`
	EngineStats map[string]int       `json:"engine_stats"`
	Errors      []string             `json:"errors,omitempty"`
}

// queryCacheEntry holds a cached query result with expiry.
type queryCacheEntry struct {
	response  *QueryResponse
	expiresAt time.Time
}

// V2QueryService provides native query execution without UQL translation.
type V2QueryService struct {
	engineRegistry *engine.EngineRegistry

	// Query result cache: avoids consuming quota for repeated identical queries.
	cacheMu  sync.RWMutex
	cache    map[string]*queryCacheEntry
	cacheTTL time.Duration
}

// NewV2QueryService creates a new V2 query service.
func NewV2QueryService(engineRegistry *engine.EngineRegistry) *V2QueryService {
	return &V2QueryService{
		engineRegistry: engineRegistry,
		cache:          make(map[string]*queryCacheEntry),
		cacheTTL:       DefaultQueryCacheTTL,
	}
}

// SetCacheTTL overrides the default query cache TTL.
func (s *V2QueryService) SetCacheTTL(ttl time.Duration) {
	s.cacheTTL = ttl
}

// cacheKey builds a deterministic cache key from the query map.
func cacheKey(queries map[string]string, pageSize int) string {
	keys := make([]string, 0, len(queries))
	for k := range queries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s;", k, queries[k])
	}
	fmt.Fprintf(h, "ps=%d", pageSize)
	return fmt.Sprintf("%x", h.Sum(nil))[:16]
}

func (s *V2QueryService) getCached(key string) (*QueryResponse, bool) {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	entry, ok := s.cache[key]
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	return entry.response, true
}

func (s *V2QueryService) putCached(key string, resp *QueryResponse) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if len(s.cache) >= MaxQueryCacheEntries {
		s.cache = make(map[string]*queryCacheEntry)
	}
	s.cache[key] = &queryCacheEntry{
		response:  resp,
		expiresAt: time.Now().Add(s.cacheTTL),
	}
}

// ExecuteNativeQuery executes queries using engine-native syntax.
// Results are cached for a short TTL to avoid consuming quota on repeated identical queries.
func (s *V2QueryService) ExecuteNativeQuery(ctx context.Context, queries map[string]string, pageSize int) (*QueryResponse, error) {
	if len(queries) == 0 {
		return nil, fmt.Errorf("at least one engine query must be specified")
	}
	if pageSize <= 0 {
		pageSize = 50
	}

	// Check cache first.
	key := cacheKey(queries, pageSize)
	if cached, ok := s.getCached(key); ok {
		return cached, nil
	}

	var mu sync.Mutex
	var allAssets []model.UnifiedAsset
	engineStats := make(map[string]int)
	var errors []string

	var wg sync.WaitGroup
	for engineName, query := range queries {
		wg.Add(1)
		go func(engineName, query string) {
			defer wg.Done()

			adapter, err := s.engineRegistry.GetAdapter(engineName)
			if err != nil {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("engine %s not found: %v", engineName, err))
				mu.Unlock()
				return
			}

			meta := adapter.Meta()
			if !meta.Enabled {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("engine %s is disabled", engineName))
				mu.Unlock()
				return
			}

			if !adapter.IsAuthenticated() {
				if err := adapter.Authenticate(ctx); err != nil {
					mu.Lock()
					errors = append(errors, fmt.Sprintf("failed to authenticate engine %s: %v", engineName, err))
					mu.Unlock()
					return
				}
			}

			// Quota check: skip engines with exhausted quota
			if quota, err := adapter.GetQuota(ctx); err == nil && quota != nil {
				if quota.HasAPIKey && quota.APIKeyBalance <= 0 {
					mu.Lock()
					errors = append(errors, fmt.Sprintf("engine %s quota exhausted", engineName))
					mu.Unlock()
					return
				}
			}

			opts := engine.SearchOptions{PageSize: pageSize, Page: 1}
			result, err := adapter.Search(ctx, query, opts)
			if err != nil {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("search failed for engine %s: %v", engineName, err))
				mu.Unlock()
				return
			}
			if result == nil {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("no result returned from engine %s", engineName))
				mu.Unlock()
				return
			}

			mu.Lock()
			for _, asset := range result.Assets {
				unifiedAsset := model.UnifiedAsset{
					IP:          asset.IP,
					Port:        asset.Port,
					Protocol:    asset.Protocol,
					Host:        asset.Host,
					URL:         asset.URL,
					Title:       asset.Title,
					BodySnippet: asset.Banner,
					Server:      asset.Server,
					StatusCode:  asset.StatusCode,
					CountryCode: extractStringFromExtra(asset.Extra, "country", "country_code"),
					Region:      extractStringFromExtra(asset.Extra, "region", "region_code"),
					City:        extractStringFromExtra(asset.Extra, "city"),
					ASN:         extractStringFromExtra(asset.Extra, "asn"),
					Org:         extractStringFromExtra(asset.Extra, "org"),
					ISP:         extractStringFromExtra(asset.Extra, "isp"),
					Source:      asset.Source,
					Headers:     parseHeaderString(asset.Header),
					Extra:       asset.Extra,
				}
				allAssets = append(allAssets, unifiedAsset)
			}
			engineStats[engineName] = len(result.Assets)
			mu.Unlock()
		}(engineName, query)
	}

	wg.Wait()

	resp := &QueryResponse{
		Assets:      allAssets,
		TotalCount:  len(allAssets),
		EngineStats: engineStats,
		Errors:      errors,
	}

	// Cache successful results only.
	if len(errors) == 0 && len(allAssets) > 0 {
		s.putCached(key, resp)
	}

	return resp, nil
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

// GetQuotaStatus returns quota status for all authenticated engines.
func (s *V2QueryService) GetQuotaStatus(ctx context.Context) map[string]*engine.QuotaStatus {
	return s.engineRegistry.GetQuotaStatus(ctx)
}

func extractStringFromExtra(extra map[string]interface{}, keys ...string) string {
	if extra == nil {
		return ""
	}
	for _, key := range keys {
		if v, ok := extra[key]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func parseHeaderString(header string) map[string]string {
	result := make(map[string]string)
	if header == "" {
		return result
	}
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if key != "" {
			result[key] = val
		}
	}
	return result
}
