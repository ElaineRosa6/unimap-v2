package processor

import (
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
)

// ReliabilityLevel represents the reliability of an asset based on cross-validation
type ReliabilityLevel int

const (
	// ReliabilityL0 - Single engine, no verification (lowest)
	ReliabilityL0 ReliabilityLevel = iota
	// ReliabilityL1 - Single engine + port verification
	ReliabilityL1
	// ReliabilityL2 - 2 engines cross-validation + port verification
	ReliabilityL2
	// ReliabilityL3 - 3+ engines cross-validation + port verification + history consistency (highest)
	ReliabilityL3
)

// String returns the string representation of ReliabilityLevel
func (r ReliabilityLevel) String() string {
	switch r {
	case ReliabilityL0:
		return "L0"
	case ReliabilityL1:
		return "L1"
	case ReliabilityL2:
		return "L2"
	case ReliabilityL3:
		return "L3"
	default:
		return "L0"
	}
}

// ProcessedAsset represents an asset after processing with reliability information
type ProcessedAsset struct {
	*model.UnifiedAsset
	Reliability  ReliabilityLevel    `json:"reliability"`
	SourceCount  int                 `json:"source_count"`
	Sources      []string            `json:"sources"`
	Verified     bool                `json:"verified"`
	Verification *model.Verification `json:"verification,omitempty"`
	Annotations  *model.Annotation   `json:"annotations,omitempty"`
	FirstSeen    time.Time           `json:"first_seen"`
	LastSeen     time.Time           `json:"last_seen"`
}

// EngineResultStats holds statistics for a single engine's results
type EngineResultStats struct {
	Engine      string `json:"engine"`
	TotalAssets int    `json:"total_assets"`
	Errors      int    `json:"errors"`
	Duration    int64  `json:"duration_ms"`
}

// ExecuteStats holds overall execution statistics
type ExecuteStats struct {
	TotalAssets    int `json:"total_assets"`
	UniqueAssets   int `json:"unique_assets"`
	VerifiedAssets int `json:"verified_assets"`
	L0Count        int `json:"l0_count"`
	L1Count        int `json:"l1_count"`
	L2Count        int `json:"l2_count"`
	L3Count        int `json:"l3_count"`
}

// AssetKey is the deduplication key for assets (ip:port)
type AssetKey struct {
	IP   string
	Port int
}
