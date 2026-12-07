package processor

import (
	"fmt"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/stretchr/testify/assert"
)

func TestProcess_Deduplication(t *testing.T) {
	p := NewResultProcessor()

	// Create results from two engines with overlapping assets
	results := []*EngineRawResult{
		{
			Engine: "fofa",
			Assets: []model.UnifiedAsset{
				{IP: "1.2.3.4", Port: 80, Protocol: "http", Host: "example.com"},
				{IP: "1.2.3.4", Port: 443, Protocol: "https", Host: "example.com"},
			},
			Duration: 100,
		},
		{
			Engine: "hunter",
			Assets: []model.UnifiedAsset{
				{IP: "1.2.3.4", Port: 80, Protocol: "http", Title: "Example"},
				{IP: "5.6.7.8", Port: 80, Protocol: "http", Host: "other.com"},
			},
			Duration: 150,
		},
	}

	processed := p.Process(results)

	// Should have 3 unique assets (deduplicated by ip:port)
	if len(processed) != 3 {
		t.Errorf("expected 3 unique assets, got %d", len(processed))
	}

	// Find the asset with ip:1.2.3.4:80 (should have 2 sources)
	for _, asset := range processed {
		if asset.IP == "1.2.3.4" && asset.Port == 80 {
			if asset.SourceCount != 2 {
				t.Errorf("expected source count 2 for 1.2.3.4:80, got %d", asset.SourceCount)
			}
			if asset.Reliability != ReliabilityL0 {
				t.Errorf("expected reliability L0 (not verified), got %v", asset.Reliability)
			}
			// Should have merged host from fofa and title from hunter
			if asset.Host != "example.com" {
				t.Errorf("expected host 'example.com', got '%s'", asset.Host)
			}
			if asset.Title != "Example" {
				t.Errorf("expected title 'Example', got '%s'", asset.Title)
			}
			return
		}
	}
	t.Error("asset 1.2.3.4:80 not found")
}

func TestProcess_ReliabilityLevels(t *testing.T) {
	p := NewResultProcessor()

	// Test different source counts
	tests := []struct {
		name          string
		sourceCount   int
		verified      bool
		expectedLevel ReliabilityLevel
	}{
		{"single source, not verified", 1, false, ReliabilityL0},
		{"single source, verified", 1, true, ReliabilityL1},
		{"two sources, not verified", 2, false, ReliabilityL0},
		{"two sources, verified", 2, true, ReliabilityL2},
		{"three sources, not verified", 3, false, ReliabilityL0},
		{"three sources, verified", 3, true, ReliabilityL3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			level := p.calculateLevel(tt.sourceCount, tt.verified)
			if level != tt.expectedLevel {
				t.Errorf("expected %v, got %v", tt.expectedLevel, level)
			}
		})
	}
}

func TestFilterByReliability(t *testing.T) {
	p := NewResultProcessor()

	assets := []*ProcessedAsset{
		{Reliability: ReliabilityL0},
		{Reliability: ReliabilityL1},
		{Reliability: ReliabilityL2},
		{Reliability: ReliabilityL3},
	}

	// Filter L1+
	filtered := p.FilterByReliability(assets, ReliabilityL1)
	if len(filtered) != 3 {
		t.Errorf("expected 3 assets with L1+, got %d", len(filtered))
	}

	// Filter L2+
	filtered = p.FilterByReliability(assets, ReliabilityL2)
	if len(filtered) != 2 {
		t.Errorf("expected 2 assets with L2+, got %d", len(filtered))
	}

	// Filter L3 only
	filtered = p.FilterByReliability(assets, ReliabilityL3)
	if len(filtered) != 1 {
		t.Errorf("expected 1 asset with L3, got %d", len(filtered))
	}
}

func TestGetStats(t *testing.T) {
	p := NewResultProcessor()

	assets := []*ProcessedAsset{
		{Reliability: ReliabilityL0, Verified: false},
		{Reliability: ReliabilityL1, Verified: true},
		{Reliability: ReliabilityL2, Verified: true},
		{Reliability: ReliabilityL3, Verified: true},
	}

	stats := p.GetStats(assets)

	if stats.TotalAssets != 4 {
		t.Errorf("expected 4 total assets, got %d", stats.TotalAssets)
	}
	if stats.VerifiedAssets != 3 {
		t.Errorf("expected 3 verified assets, got %d", stats.VerifiedAssets)
	}
	if stats.L0Count != 1 {
		t.Errorf("expected 1 L0 asset, got %d", stats.L0Count)
	}
	if stats.L1Count != 1 {
		t.Errorf("expected 1 L1 asset, got %d", stats.L1Count)
	}
	if stats.L2Count != 1 {
		t.Errorf("expected 1 L2 asset, got %d", stats.L2Count)
	}
	if stats.L3Count != 1 {
		t.Errorf("expected 1 L3 asset, got %d", stats.L3Count)
	}
}

func TestReliabilityLevel_String(t *testing.T) {
	tests := []struct {
		level    ReliabilityLevel
		expected string
	}{
		{ReliabilityL0, "L0"},
		{ReliabilityL1, "L1"},
		{ReliabilityL2, "L2"},
		{ReliabilityL3, "L3"},
	}

	for _, tt := range tests {
		if got := tt.level.String(); got != tt.expected {
			t.Errorf("ReliabilityLevel.String() = %v, want %v", got, tt.expected)
		}
	}
}

func TestMarkVerified(t *testing.T) {
	p := NewResultProcessor()

	assets := []*ProcessedAsset{
		{
			UnifiedAsset: &model.UnifiedAsset{IP: "1.2.3.4", Port: 80},
			SourceCount:  2,
			Verified:     false,
			Reliability:  ReliabilityL0,
		},
		{
			UnifiedAsset: &model.UnifiedAsset{IP: "1.2.3.4", Port: 443},
			SourceCount:  1,
			Verified:     false,
			Reliability:  ReliabilityL0,
		},
	}

	verifiedKeys := map[AssetKey]bool{
		{IP: "1.2.3.4", Port: 80}: true,
	}

	p.MarkVerified(assets, verifiedKeys)

	if !assets[0].Verified {
		t.Error("expected asset 1.2.3.4:80 to be verified")
	}
	if assets[0].Reliability != ReliabilityL2 {
		t.Errorf("expected reliability L2 for verified 2-source asset, got %v", assets[0].Reliability)
	}

	if assets[1].Verified {
		t.Error("expected asset 1.2.3.4:443 to not be verified")
	}
	if assets[1].Reliability != ReliabilityL0 {
		t.Errorf("expected reliability L0 for unverified asset, got %v", assets[1].Reliability)
	}
}

func TestProcess_EmptyResults(t *testing.T) {
	p := NewResultProcessor()

	processed := p.Process(nil)
	if len(processed) != 0 {
		t.Errorf("expected 0 assets from nil results, got %d", len(processed))
	}

	processed = p.Process([]*EngineRawResult{})
	if len(processed) != 0 {
		t.Errorf("expected 0 assets from empty results, got %d", len(processed))
	}
}

func TestProcess_ErrorResults(t *testing.T) {
	p := NewResultProcessor()

	results := []*EngineRawResult{
		{
			Engine: "fofa",
			Assets: []model.UnifiedAsset{
				{IP: "1.2.3.4", Port: 80},
			},
			Duration: 100,
		},
		{
			Engine:   "hunter",
			Error:    fmt.Errorf("connection refused"),
			Duration: 50,
		},
	}

	processed := p.Process(results)

	// Should only have 1 asset (from successful engine)
	if len(processed) != 1 {
		t.Errorf("expected 1 asset, got %d", len(processed))
	}
}

func TestProcess_MergeInfo(t *testing.T) {
	p := NewResultProcessor()

	results := []*EngineRawResult{
		{
			Engine: "fofa",
			Assets: []model.UnifiedAsset{
				{
					IP:          "1.2.3.4",
					Port:        80,
					Protocol:    "http",
					Host:        "example.com",
					CountryCode: "CN",
				},
			},
			Duration: 100,
		},
		{
			Engine: "hunter",
			Assets: []model.UnifiedAsset{
				{
					IP:       "1.2.3.4",
					Port:     80,
					Protocol: "http",
					Title:    "Example Page",
					Server:   "nginx/1.18",
					ASN:      "AS12345",
				},
			},
			Duration: 150,
		},
	}

	processed := p.Process(results)

	if len(processed) != 1 {
		t.Fatalf("expected 1 asset, got %d", len(processed))
	}

	asset := processed[0]
	if asset.Host != "example.com" {
		t.Errorf("expected host 'example.com', got '%s'", asset.Host)
	}
	if asset.Title != "Example Page" {
		t.Errorf("expected title 'Example Page', got '%s'", asset.Title)
	}
	if asset.Server != "nginx/1.18" {
		t.Errorf("expected server 'nginx/1.18', got '%s'", asset.Server)
	}
	if asset.CountryCode != "CN" {
		t.Errorf("expected country 'CN', got '%s'", asset.CountryCode)
	}
	if asset.ASN != "AS12345" {
		t.Errorf("expected ASN 'AS12345', got '%s'", asset.ASN)
	}
	if asset.SourceCount != 2 {
		t.Errorf("expected source count 2, got %d", asset.SourceCount)
	}
	if asset.FirstSeen.IsZero() || asset.FirstSeen.After(time.Now()) {
		t.Errorf("expected valid first_seen time, got %v", asset.FirstSeen)
	}
}

func TestMergeAssetInfoFillsBodySnippetOnlyWhenEmpty(t *testing.T) {
	p := NewResultProcessor()

	target := &model.UnifiedAsset{}
	p.mergeAssetInfo(target, &model.UnifiedAsset{BodySnippet: "first banner"})
	assert.Equal(t, "first banner", target.BodySnippet)

	p.mergeAssetInfo(target, &model.UnifiedAsset{BodySnippet: "second banner"})
	assert.Equal(t, "first banner", target.BodySnippet, "已有 Banner 不能被子来源覆盖")
}

func TestMergeAssetInfoFillsMissingOrEmptyExtraBodyOnly(t *testing.T) {
	p := NewResultProcessor()

	tests := []struct {
		name   string
		target *model.UnifiedAsset
	}{
		{
			name:   "missing key",
			target: &model.UnifiedAsset{Extra: map[string]interface{}{"country": "CN"}},
		},
		{
			name:   "nil value",
			target: &model.UnifiedAsset{Extra: map[string]interface{}{"body": nil}},
		},
		{
			name:   "empty string",
			target: &model.UnifiedAsset{Extra: map[string]interface{}{"body": ""}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p.mergeAssetInfo(tc.target, &model.UnifiedAsset{
				Extra: map[string]interface{}{"body": "later body"},
			})
			assert.Equal(t, "later body", tc.target.Extra["body"])
		})
	}

	target := &model.UnifiedAsset{Extra: map[string]interface{}{"body": "first body"}}
	p.mergeAssetInfo(target, &model.UnifiedAsset{
		Extra: map[string]interface{}{"body": "later body"},
	})
	assert.Equal(t, "first body", target.Extra["body"], "非空正文不能被后到来源覆盖")
}

func TestProcess_EqualScoreOrderIsDeterministic(t *testing.T) {
	p := NewResultProcessor()
	results := []*EngineRawResult{
		{
			Engine: "mock",
			Assets: []model.UnifiedAsset{
				{IP: "10.0.0.2", Port: 443, Protocol: "https"},
				{IP: "10.0.0.1", Port: 80, Protocol: "http"},
			},
		},
	}

	for i := 0; i < 20; i++ {
		processed := p.Process(results)
		if len(processed) != 2 {
			t.Fatalf("run %d: expected 2 assets, got %d", i, len(processed))
		}
		if processed[0].IP != "10.0.0.1" || processed[1].IP != "10.0.0.2" {
			t.Fatalf("run %d: expected IP-sorted order, got %s then %s", i, processed[0].IP, processed[1].IP)
		}
		if processed[0].Port != 80 || processed[1].Port != 443 {
			t.Fatalf("run %d: unexpected ports %d, %d", i, processed[0].Port, processed[1].Port)
		}
	}
}

func TestRefreshReliability_ReSortsVerifiedAssetsFirst(t *testing.T) {
	p := NewResultProcessor()
	assets := p.Process([]*EngineRawResult{
		{
			Engine: "fofa",
			Assets: []model.UnifiedAsset{
				{IP: "1.1.1.1", Port: 80},
				{IP: "9.9.9.9", Port: 80},
			},
		},
	})
	// Initially both are L0 so 1.1.1.1 precedes 9.9.9.9.
	if assets[0].IP != "1.1.1.1" {
		t.Fatalf("expected 1.1.1.1 first before verification, got %s", assets[0].IP)
	}
	assets[1].Verified = true
	p.RefreshReliability(assets)
	if assets[0].IP != "9.9.9.9" || assets[0].Reliability != ReliabilityL1 {
		t.Fatalf("expected verified L1 asset 9.9.9.9 sorted first, got %s (%v)", assets[0].IP, assets[0].Reliability)
	}
}
