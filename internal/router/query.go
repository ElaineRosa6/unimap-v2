package router

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/unimap-icp-hunter/project/internal/annotator"
	"github.com/unimap-icp-hunter/project/internal/auth"
	"github.com/unimap-icp-hunter/project/internal/engine"
	"github.com/unimap-icp-hunter/project/internal/model"
	"github.com/unimap-icp-hunter/project/internal/verifier"
)

// ChannelType represents the query channel type
type ChannelType string

const (
	ChannelAPI     ChannelType = "api"
	ChannelBrowser ChannelType = "browser"
	ChannelBoth    ChannelType = "both"
)

// EngineChoice represents an engine selection with reasoning
type EngineChoice struct {
	Engine        string
	Channel       ChannelType
	Reason        string
	EstimatedCost float64
	EstimatedResult int
}

// QueryDecision represents the routing decision
type QueryDecision struct {
	PrimaryChannel  ChannelType
	FallbackChannel ChannelType
	Engines         []EngineChoice
}

// QueryRouter handles query routing decisions
type QueryRouter struct {
	authManager *auth.AuthManager
	registry    *engine.EngineRegistry
}

// NewQueryRouter creates a new query router
func NewQueryRouter(authManager *auth.AuthManager, registry *engine.EngineRegistry) *QueryRouter {
	return &QueryRouter{
		authManager: authManager,
		registry:    registry,
	}
}

// Decide determines the optimal query strategy
//
// DEPRECATED: This method implements Go-side intelligent routing which conflicts with v2 architecture.
// In v2, AI Agent makes all intelligent decisions and generates native engine queries directly.
func (r *QueryRouter) Decide(ctx context.Context, req *model.SearchRequest) (*QueryDecision, error) {
	if len(req.Engines) == 0 {
		req.Engines = r.registry.ListAdapters()
	}

	decision := &QueryDecision{
		Engines: make([]EngineChoice, 0),
	}

	availableEngines := make([]EngineChoice, 0)

	for _, engineName := range req.Engines {
		adapter, err := r.registry.GetAdapter(engineName)
		if err != nil {
			continue
		}

		quotaStatus, err := adapter.GetQuota(ctx)
		if err != nil {
			continue
		}

		meta := adapter.Meta()

		if quotaStatus.HasAPIKey && quotaStatus.APIKeyBalance > 0 {
			availableEngines = append(availableEngines, EngineChoice{
				Engine:        engineName,
				Channel:       ChannelAPI,
				Reason:        fmt.Sprintf("API key available with balance %.2f", quotaStatus.APIKeyBalance),
				EstimatedCost: meta.CostModel.CostPerQuery,
			})
		}

		if quotaStatus.IsBrowserLogged {
			channel := ChannelBrowser
			if quotaStatus.HasAPIKey {
				channel = ChannelBoth
			}

			availableEngines = append(availableEngines, EngineChoice{
				Engine:  engineName,
				Channel: channel,
				Reason:  "Browser login available",
			})
		}
	}

	if len(availableEngines) == 0 {
		return nil, fmt.Errorf("no authenticated engines available for query")
	}

	decision.Engines = availableEngines

	if len(availableEngines) > 0 {
		decision.PrimaryChannel = availableEngines[0].Channel
		if len(availableEngines) > 1 {
			decision.FallbackChannel = availableEngines[1].Channel
		}
	}

	return decision, nil
}

// ExecuteQuery executes the query based on the routing decision
type QueryExecutor struct {
	registry    *engine.EngineRegistry
	merger      *ResultMerger
	verifier    *verifier.PortVerifier
	annotator   *annotator.AnnotationEngine
	cache       *verifier.VerificationCache
}

// NewQueryExecutor creates a new query executor
func NewQueryExecutor(registry *engine.EngineRegistry) *QueryExecutor {
	return &QueryExecutor{
		registry:  registry,
		merger:    NewResultMerger(),
		verifier:  verifier.NewPortVerifier(),
		annotator: annotator.NewAnnotationEngine(),
		cache:     verifier.NewVerificationCache(24 * time.Hour),
	}
}

// Execute executes queries across selected engines
func (e *QueryExecutor) Execute(ctx context.Context, req *model.SearchRequest, decision *QueryDecision) (*model.SearchResult, error) {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allAssets []*model.Asset
		errors    []string
	)

	for _, choice := range decision.Engines {
		wg.Add(1)

		go func(choice EngineChoice) {
			defer wg.Done()

			adapter, err := e.registry.GetAdapter(choice.Engine)
			if err != nil {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("engine %s: %v", choice.Engine, err))
				mu.Unlock()
				return
			}

			opts := engine.SearchOptions{
				MaxAssets: req.MaxAssets,
				Page:      1,
				PageSize:  req.MaxAssets,
			}
			if opts.PageSize <= 0 {
				opts.PageSize = 100
			}

			result, err := adapter.Search(ctx, req.Query, opts)
			if err != nil {
				mu.Lock()
				errors = append(errors, fmt.Sprintf("engine %s search: %v", choice.Engine, err))
				mu.Unlock()
				return
			}

			mu.Lock()
			allAssets = append(allAssets, result.Assets...)
			mu.Unlock()
		}(choice)
	}

	wg.Wait()

	if len(allAssets) == 0 && len(errors) > 0 {
		return nil, fmt.Errorf("all engines failed: %v", errors)
	}

	merged := e.merger.Merge(allAssets)

	if req.VerifyAlive {
		merged = e.verifier.VerifyBatch(ctx, merged)
	}

	merged = e.annotator.AnnotateBatch(merged)

	result := &model.SearchResult{
		Assets:      merged,
		Total:       len(merged),
		Duplicates:  len(allAssets) - len(merged),
	}

	if len(errors) > 0 {
		result.Error = errors[0]
	}

	return result, nil
}

// ResultMerger merges results from multiple engines
type ResultMerger struct {
}

// NewResultMerger creates a new result merger
func NewResultMerger() *ResultMerger {
	return &ResultMerger{}
}

// Merge merges assets from multiple engines, removing duplicates
func (m *ResultMerger) Merge(assets []*model.Asset) []*model.Asset {
	seen := make(map[string]*model.Asset)

	for _, asset := range assets {
		key := fmt.Sprintf("%s:%d", asset.IP, asset.Port)

		if existing, exists := seen[key]; exists {
			if !contains(existing.Sources, asset.Source) {
				existing.Sources = append(existing.Sources, asset.Source)
			}
			if asset.VerifiedTime.After(existing.VerifiedTime) {
				existing.VerifiedTime = asset.VerifiedTime
			}
		} else {
			seen[key] = asset
		}
	}

	result := make([]*model.Asset, 0, len(seen))
	for _, asset := range seen {
		result = append(result, asset)
	}

	return result
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
