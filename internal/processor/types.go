package processor

import (
	"fmt"
	"strconv"
	"strings"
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

// MarshalJSON renders the level in the documented L0-L3 form. Both HTTP search
// endpoints already report the level through String(), so without this the
// Skill and MCP surfaces would hand an LLM a bare integer for the same field.
func (r ReliabilityLevel) MarshalJSON() ([]byte, error) {
	return []byte(`"` + r.String() + `"`), nil
}

// UnmarshalJSON accepts the documented L0-L3 form and, so that snapshots
// written before this format stay loadable, the numeric form.
func (r *ReliabilityLevel) UnmarshalJSON(data []byte) error {
	switch strings.ToUpper(strings.Trim(string(data), `"`)) {
	case "L0":
		*r = ReliabilityL0
	case "L1":
		*r = ReliabilityL1
	case "L2":
		*r = ReliabilityL2
	case "L3":
		*r = ReliabilityL3
	default:
		level, err := strconv.Atoi(strings.Trim(string(data), `"`))
		if err != nil || level < int(ReliabilityL0) || level > int(ReliabilityL3) {
			return fmt.Errorf("invalid reliability level: %s", data)
		}
		*r = ReliabilityLevel(level)
	}
	return nil
}

// ProcessedAsset represents an asset after processing with reliability information
type ProcessedAsset struct {
	*model.UnifiedAsset
	Reliability ReliabilityLevel `json:"reliability"`
	SourceCount int              `json:"source_count"`
	Sources     []string         `json:"sources"`
	// Hosts lists every hostname seen for this endpoint when more than one was
	// reported, with the engines that reported each. A shared endpoint (one
	// IP:port serving several vhosts) keeps all of them; the first host used to
	// be the only survivor.
	Hosts        []HostEvidence      `json:"hosts,omitempty"`
	Verified     bool                `json:"verified"`
	Verification *model.Verification `json:"verification,omitempty"`
	Annotations  *model.Annotation   `json:"annotations,omitempty"`
	FirstSeen    time.Time           `json:"first_seen"`
	LastSeen     time.Time           `json:"last_seen"`
}

// HostEvidence is one hostname observed for an endpoint together with the
// engines that reported it.
type HostEvidence struct {
	Host    string   `json:"host"`
	Sources []string `json:"sources"`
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

// AssetKey is the deduplication key for assets. IP+Port identifies an endpoint;
// Host is used only for records that have no IP (domain-only results), because
// those would otherwise all collapse onto {"", 0}.
type AssetKey struct {
	IP   string
	Port int
	// Host is the lower-cased hostname of a record without an IP. It keeps
	// unrelated domain-only records from being merged into one another.
	Host string
}
