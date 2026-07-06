package processor

import (
	"sort"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// ResultProcessor handles deduplication, merging, and reliability scoring
type ResultProcessor struct {
	mu sync.RWMutex
}

// NewResultProcessor creates a new ResultProcessor
func NewResultProcessor() *ResultProcessor {
	return &ResultProcessor{}
}

// Process processes raw engine results: deduplication, merging, and reliability scoring
func (p *ResultProcessor) Process(results []*EngineRawResult) []*ProcessedAsset {
	// Step 1: Collect all assets with source information
	assetMap := p.collectAssets(results)

	// Step 2: Calculate reliability for each asset
	processed := p.calculateReliability(assetMap)

	// Step 3: Sort by reliability (descending) then by source count
	sort.Slice(processed, func(i, j int) bool {
		if processed[i].Reliability != processed[j].Reliability {
			return processed[i].Reliability > processed[j].Reliability
		}
		return processed[i].SourceCount > processed[j].SourceCount
	})

	return processed
}

// FilterByReliability filters assets by minimum reliability level
func (p *ResultProcessor) FilterByReliability(assets []*ProcessedAsset, minReliability ReliabilityLevel) []*ProcessedAsset {
	var filtered []*ProcessedAsset
	for _, asset := range assets {
		if asset.Reliability >= minReliability {
			filtered = append(filtered, asset)
		}
	}
	return filtered
}

// EngineRawResult holds raw results from a single engine
type EngineRawResult struct {
	Engine    string
	Assets    []model.UnifiedAsset
	Error     error
	Duration  int64
}

// assetEntry tracks an asset across multiple sources
type assetEntry struct {
	asset     *model.UnifiedAsset
	sources   map[string]bool
	verified  bool
	firstSeen time.Time
	lastSeen  time.Time
}

// collectAssets collects all assets from multiple engine results
func (p *ResultProcessor) collectAssets(results []*EngineRawResult) map[AssetKey]*assetEntry {
	assetMap := make(map[AssetKey]*assetEntry)
	now := time.Now()

	for _, result := range results {
		if result.Error != nil {
			continue
		}

		for i := range result.Assets {
			asset := &result.Assets[i]
			key := AssetKey{IP: asset.IP, Port: asset.Port}

			entry, exists := assetMap[key]
			if !exists {
				entry = &assetEntry{
					asset:     asset,
					sources:   make(map[string]bool),
					firstSeen: now,
					lastSeen:  now,
				}
				assetMap[key] = entry
			}

			// Track source
			entry.sources[result.Engine] = true

			// Update last seen
			if now.After(entry.lastSeen) {
				entry.lastSeen = now
			}

			// Merge additional information from the new asset
			p.mergeAssetInfo(entry.asset, asset)
		}
	}

	return assetMap
}

// mergeAssetInfo merges additional information from source into target
func (p *ResultProcessor) mergeAssetInfo(target, source *model.UnifiedAsset) {
	if target.Host == "" && source.Host != "" {
		target.Host = source.Host
	}
	if target.URL == "" && source.URL != "" {
		target.URL = source.URL
	}
	if target.Title == "" && source.Title != "" {
		target.Title = source.Title
	}
	if target.BodySnippet == "" && source.BodySnippet != "" {
		target.BodySnippet = source.BodySnippet
	}
	if target.Server == "" && source.Server != "" {
		target.Server = source.Server
	}
	if target.CountryCode == "" && source.CountryCode != "" {
		target.CountryCode = source.CountryCode
	}
	if target.Region == "" && source.Region != "" {
		target.Region = source.Region
	}
	if target.City == "" && source.City != "" {
		target.City = source.City
	}
	if target.ASN == "" && source.ASN != "" {
		target.ASN = source.ASN
	}
	if target.Org == "" && source.Org != "" {
		target.Org = source.Org
	}
	if target.ISP == "" && source.ISP != "" {
		target.ISP = source.ISP
	}
	if target.Protocol == "" && source.Protocol != "" {
		target.Protocol = source.Protocol
	}
}

// calculateReliability calculates reliability level for each asset
func (p *ResultProcessor) calculateReliability(assetMap map[AssetKey]*assetEntry) []*ProcessedAsset {
	processed := make([]*ProcessedAsset, 0, len(assetMap))

	for _, entry := range assetMap {
		sourceCount := len(entry.sources)
		sources := make([]string, 0, sourceCount)
		for src := range entry.sources {
			sources = append(sources, src)
		}

		// Calculate reliability based on source count and verification
		reliability := p.calculateLevel(sourceCount, entry.verified)

		processed = append(processed, &ProcessedAsset{
			UnifiedAsset: entry.asset,
			Reliability:  reliability,
			SourceCount:  sourceCount,
			Sources:      sources,
			Verified:     entry.verified,
			FirstSeen:    entry.firstSeen,
			LastSeen:     entry.lastSeen,
		})
	}

	return processed
}

// calculateLevel determines reliability level based on source count and verification status
func (p *ResultProcessor) calculateLevel(sourceCount int, verified bool) ReliabilityLevel {
	switch {
	case sourceCount >= 3 && verified:
		return ReliabilityL3
	case sourceCount >= 2 && verified:
		return ReliabilityL2
	case sourceCount >= 1 && verified:
		return ReliabilityL1
	default:
		return ReliabilityL0
	}
}

// MarkVerified marks assets as verified (called after port verification)
func (p *ResultProcessor) MarkVerified(assets []*ProcessedAsset, verifiedKeys map[AssetKey]bool) {
	for _, asset := range assets {
		key := AssetKey{IP: asset.IP, Port: asset.Port}
		if verifiedKeys[key] {
			asset.Verified = true
			// Recalculate reliability with verification
			asset.Reliability = p.calculateLevel(asset.SourceCount, true)
		}
	}
}

// GetStats returns statistics for processed assets
func (p *ResultProcessor) GetStats(assets []*ProcessedAsset) *ExecuteStats {
	stats := &ExecuteStats{
		TotalAssets: len(assets),
		UniqueAssets: len(assets),
	}

	for _, asset := range assets {
		if asset.Verified {
			stats.VerifiedAssets++
		}
		switch asset.Reliability {
		case ReliabilityL0:
			stats.L0Count++
		case ReliabilityL1:
			stats.L1Count++
		case ReliabilityL2:
			stats.L2Count++
		case ReliabilityL3:
			stats.L3Count++
		}
	}

	return stats
}
