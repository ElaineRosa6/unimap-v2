package service

import (
	"context"
	"fmt"
	"sync"

	"github.com/unimap-icp-hunter/project/internal/engine"
	"github.com/unimap-icp-hunter/project/internal/model"
)

// V2QueryService provides native query execution without UQL translation
type V2QueryService struct {
	engineRegistry *engine.EngineRegistry
}

// NewV2QueryService creates a new V2 query service
func NewV2QueryService(engineRegistry *engine.EngineRegistry) *V2QueryService {
	return &V2QueryService{
		engineRegistry: engineRegistry,
	}
}

// ExecuteNativeQuery executes queries using engine-native syntax
func (s *V2QueryService) ExecuteNativeQuery(ctx context.Context, queries map[string]string, pageSize int) (*QueryResponse, error) {
	if len(queries) == 0 {
		return nil, fmt.Errorf("at least one engine query must be specified")
	}

	if pageSize <= 0 {
		pageSize = 50
	}

	var mu sync.Mutex
	var allAssets []model.UnifiedAsset
	engineStats := make(map[string]int)
	var errors []string

	// Execute queries in parallel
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

			// Check if engine is enabled
			meta := adapter.Meta()
			if !meta.Enabled {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("engine %s is disabled", engineName))
				mu.Unlock()
				return
			}

			// Authenticate if needed
			if !adapter.IsAuthenticated() {
				if err := adapter.Authenticate(ctx); err != nil {
					mu.Lock()
					errors = append(errors, fmt.Sprintf("failed to authenticate engine %s: %v", engineName, err))
					mu.Unlock()
					return
				}
			}

			// Execute search
			opts := engine.SearchOptions{
				PageSize: pageSize,
				Page:     1,
			}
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

			// Add results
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
					CountryCode: "", // TODO: Map from asset.Extra if available
					Region:      "",  // TODO: Map from asset.Extra if available
					City:        "",  // TODO: Map from asset.Extra if available
					ASN:         "",  // TODO: Map from asset.Extra if available
					Org:         "",  // TODO: Map from asset.Extra if available
					ISP:         "",  // TODO: Map from asset.Extra if available
					Source:      asset.Source,
					Headers:     make(map[string]string), // TODO: Parse from asset.Header if needed
					Extra:       asset.Extra,
				}
				allAssets = append(allAssets, unifiedAsset)
			}
			engineStats[engineName] = len(result.Assets)
			mu.Unlock()
		}(engineName, query)
	}

	wg.Wait()

	return &QueryResponse{
		Assets:      allAssets,
		TotalCount:  len(allAssets),
		EngineStats: engineStats,
		Errors:      errors,
	}, nil
}

// GetAvailableEngines returns list of available engines
func (s *V2QueryService) GetAvailableEngines() []string {
	return s.engineRegistry.ListAdapters()
}

// GetEngineCapabilities returns capabilities for a specific engine
func (s *V2QueryService) GetEngineCapabilities(engineName string) (*engine.EngineCapabilities, error) {
	adapter, err := s.engineRegistry.GetAdapter(engineName)
	if err != nil {
		return nil, err
	}
	capabilities := adapter.Capabilities()
	return &capabilities, nil
}