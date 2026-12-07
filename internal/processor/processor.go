package processor

import (
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// ResultProcessor handles deduplication, merging, and reliability scoring
type ResultProcessor struct {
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

	// Step 3: Sort by reliability (descending), then source count, then IP/port.
	// calculateReliability ranges a map, so equal-score assets otherwise permute
	// across runs (CI TestQueryCache saw Assets[0]==10.0.0.2 instead of 10.0.0.1).
	sortProcessedAssets(processed)

	return processed
}

func sortProcessedAssets(processed []*ProcessedAsset) {
	sort.Slice(processed, func(i, j int) bool {
		if processed[i].Reliability != processed[j].Reliability {
			return processed[i].Reliability > processed[j].Reliability
		}
		if processed[i].SourceCount != processed[j].SourceCount {
			return processed[i].SourceCount > processed[j].SourceCount
		}
		if processed[i].IP != processed[j].IP {
			return processed[i].IP < processed[j].IP
		}
		if processed[i].Port != processed[j].Port {
			return processed[i].Port < processed[j].Port
		}
		// Domain-only records share IP="" and Port=0, so they need the host to
		// stay in a deterministic order across runs.
		return processed[i].Host < processed[j].Host
	})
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

// RefreshReliability recalculates levels after verification or enrichment and re-sorts.
func (p *ResultProcessor) RefreshReliability(assets []*ProcessedAsset) {
	for _, asset := range assets {
		asset.Reliability = p.calculateLevel(asset.SourceCount, asset.Verified)
	}
	sortProcessedAssets(assets)
}

// EngineRawResult holds raw results from a single engine
type EngineRawResult struct {
	Engine   string
	Assets   []model.UnifiedAsset
	Error    error
	Duration int64
	// Pagination records how much of the upstream match set this engine
	// actually delivered, so a caller can tell "the engine only has 3 matches"
	// apart from "we asked for page 1 of 12,000".
	Pagination engine.Pagination
	// Cost carries the consumption evidence this engine's response actually
	// contained. Its zero value is "unknown", which is what four of the five
	// engines report; nothing here is derived from configured pricing.
	Cost engine.SearchCost
	// CredentialID names the credential slot that served this call when the
	// engine runs behind a pool. Consumption and errors belong to that slot, so
	// a key switch does not silently re-attribute them to another key.
	CredentialID string
}

// assetEntry tracks an asset across multiple sources
type assetEntry struct {
	asset   *model.UnifiedAsset
	sources map[string]bool
	// hosts maps a lower-cased hostname to the engines that reported it.
	hosts     map[string]map[string]bool
	verified  bool
	firstSeen time.Time
	lastSeen  time.Time
}

// assetKey identifies the endpoint a record belongs to. IP+Port alone is not
// enough: engines do return domain-only records (ZoomEye maps hostname/domain
// into Host and leaves IP empty), and two unrelated domains both key as
// {"", 0} — the second one was silently merged into the first and lost. A
// record without an IP therefore keys by its host.
func assetKey(asset *model.UnifiedAsset) AssetKey {
	if asset == nil {
		return AssetKey{}
	}
	if asset.IP != "" {
		return AssetKey{IP: asset.IP, Port: asset.Port}
	}
	return AssetKey{Host: recordHost(asset)}
}

// recordHost normalises the hostname of a record that has no IP. The URL is the
// fallback because an engine may report only a URL.
func recordHost(asset *model.UnifiedAsset) string {
	if host := strings.ToLower(strings.TrimSpace(asset.Host)); host != "" {
		return host
	}
	raw := strings.TrimSpace(asset.URL)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return strings.ToLower(raw)
	}
	return strings.ToLower(strings.TrimSpace(parsed.Hostname()))
}

// recordHostEvidence keeps every hostname seen for one endpoint together with
// the engines that reported it. Merging one IP:port into a single asset is
// intentional; dropping the extra hostnames was not.
func recordHostEvidence(entry *assetEntry, asset *model.UnifiedAsset, engineName string) {
	host := strings.ToLower(strings.TrimSpace(asset.Host))
	if host == "" {
		return
	}
	engines, ok := entry.hosts[host]
	if !ok {
		engines = make(map[string]bool)
		entry.hosts[host] = engines
	}
	engines[engineName] = true
}

// hostEvidence lists the hostnames of a shared endpoint. A single hostname says
// nothing the asset does not already say, so it is omitted; two or more means
// the endpoint is shared and each hostname records which engines saw it.
func hostEvidence(entry *assetEntry) []HostEvidence {
	if len(entry.hosts) < 2 {
		return nil
	}
	hosts := make([]string, 0, len(entry.hosts))
	for host := range entry.hosts {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	evidence := make([]HostEvidence, 0, len(hosts))
	for _, host := range hosts {
		engines := make([]string, 0, len(entry.hosts[host]))
		for engineName := range entry.hosts[host] {
			engines = append(engines, engineName)
		}
		sort.Strings(engines)
		evidence = append(evidence, HostEvidence{Host: host, Sources: engines})
	}
	return evidence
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
			key := assetKey(asset)

			entry, exists := assetMap[key]
			if !exists {
				entry = &assetEntry{
					asset:     asset,
					sources:   make(map[string]bool),
					hosts:     make(map[string]map[string]bool),
					firstSeen: now,
					lastSeen:  now,
				}
				assetMap[key] = entry
			}

			// Track source
			entry.sources[result.Engine] = true
			recordHostEvidence(entry, asset, result.Engine)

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

// mergeAssetInfo merges additional information from source into target.
// Fields are merged only when the target value is empty and the source
// value is present. This table-driven form avoids a long chain of
// identical if-statements and keeps the merge policy explicit.
func (p *ResultProcessor) mergeAssetInfo(target, source *model.UnifiedAsset) {
	fields := []struct {
		get func(*model.UnifiedAsset) string
		set func(*model.UnifiedAsset, string)
	}{
		{func(a *model.UnifiedAsset) string { return a.Host }, func(a *model.UnifiedAsset, v string) { a.Host = v }},
		{func(a *model.UnifiedAsset) string { return a.URL }, func(a *model.UnifiedAsset, v string) { a.URL = v }},
		{func(a *model.UnifiedAsset) string { return a.Title }, func(a *model.UnifiedAsset, v string) { a.Title = v }},
		{func(a *model.UnifiedAsset) string { return a.BodySnippet }, func(a *model.UnifiedAsset, v string) { a.BodySnippet = v }},
		{func(a *model.UnifiedAsset) string { return a.Server }, func(a *model.UnifiedAsset, v string) { a.Server = v }},
		{func(a *model.UnifiedAsset) string { return a.CountryCode }, func(a *model.UnifiedAsset, v string) { a.CountryCode = v }},
		{func(a *model.UnifiedAsset) string { return a.Region }, func(a *model.UnifiedAsset, v string) { a.Region = v }},
		{func(a *model.UnifiedAsset) string { return a.City }, func(a *model.UnifiedAsset, v string) { a.City = v }},
		{func(a *model.UnifiedAsset) string { return a.ASN }, func(a *model.UnifiedAsset, v string) { a.ASN = v }},
		{func(a *model.UnifiedAsset) string { return a.Org }, func(a *model.UnifiedAsset, v string) { a.Org = v }},
		{func(a *model.UnifiedAsset) string { return a.ISP }, func(a *model.UnifiedAsset, v string) { a.ISP = v }},
		{func(a *model.UnifiedAsset) string { return a.Protocol }, func(a *model.UnifiedAsset, v string) { a.Protocol = v }},
	}

	hadBanner := target.BodySnippet != ""
	hadBody := false
	if target.Extra != nil {
		if existing, exists := target.Extra["body"]; exists && !isEmptyExtraValue(existing) {
			hadBody = true
		}
	}
	for _, f := range fields {
		tv, sv := f.get(target), f.get(source)
		if tv == "" && sv != "" {
			f.set(target, sv)
		}
	}
	bannerFromSource := !hadBanner && target.BodySnippet != ""
	bodyFromSource := !hadBody && source.Extra != nil && !isEmptyExtraValue(source.Extra["body"])
	// Extra 是各引擎的开放字段袋：只补目标里还空着的键，不覆盖先到来源已有
	// 的值。nil 与空字符串都算"还空着"——第一条来源显式给了空正文时，后到
	// 来源的非空正文仍应保留下来。截断标记只跟随真正采纳的那一份正文/Banner。
	if len(source.Extra) > 0 {
		if target.Extra == nil {
			target.Extra = make(map[string]interface{}, len(source.Extra))
		}
		for key, value := range source.Extra {
			if key == "body_truncated" && !bodyFromSource {
				continue
			}
			if key == "banner_truncated" && !bannerFromSource {
				continue
			}
			existing, exists := target.Extra[key]
			if !exists || isEmptyExtraValue(existing) {
				target.Extra[key] = value
			}
		}
	}
}

func isEmptyExtraValue(value interface{}) bool {
	if value == nil {
		return true
	}
	text, ok := value.(string)
	return ok && text == ""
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
		sort.Strings(sources)

		// Calculate reliability based on source count and verification
		reliability := p.calculateLevel(sourceCount, entry.verified)

		processed = append(processed, &ProcessedAsset{
			UnifiedAsset: entry.asset,
			Reliability:  reliability,
			SourceCount:  sourceCount,
			Sources:      sources,
			Hosts:        hostEvidence(entry),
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
		key := assetKey(asset.UnifiedAsset)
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
		TotalAssets:  len(assets),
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
