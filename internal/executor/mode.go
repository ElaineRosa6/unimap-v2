package executor

import "time"

// QueryMode defines how queries are executed
type QueryMode string

const (
	ModePassive    QueryMode = "passive"    // Engine query only, no active scanning
	ModeActive     QueryMode = "active"     // Engine query + quick port verify + annotation
	ModeAggressive QueryMode = "aggressive" // Engine query + full verify + annotation + PDTools
	ModeStealth    QueryMode = "stealth"    // Single engine, no verify, minimal footprint

	// Legacy aliases
	ModeComprehensive = ModeActive
	ModeSelective     = ModeStealth
)

// ModeConfig holds configuration for each query mode
type ModeConfig struct {
	VerifyPorts    bool          // Whether to verify port liveness
	VerifyStrategy string        // "quick", "full", or "deep"
	Annotate       bool          // Whether to run annotation engine
	CrossVerify    bool          // Whether cross-validation is required
	UsePDTools     bool          // Whether to run PDTools workflow
	Timeout        time.Duration // Query timeout
	Description    string        // Human-readable description
}

// DefaultModeConfigs holds default configurations for each mode
var DefaultModeConfigs = map[QueryMode]ModeConfig{
	ModePassive: {
		VerifyPorts: false, Annotate: false, CrossVerify: false,
		UsePDTools: false, Timeout: 60 * time.Second,
		Description: "Passive: engine queries only, no active scanning",
	},
	ModeActive: {
		VerifyPorts: true, VerifyStrategy: "quick", Annotate: true,
		CrossVerify: true, UsePDTools: false, Timeout: 120 * time.Second,
		Description: "Active: engine queries + quick port verification + annotation",
	},
	ModeAggressive: {
		VerifyPorts: true, VerifyStrategy: "full", Annotate: true,
		CrossVerify: true, UsePDTools: true, Timeout: 300 * time.Second,
		Description: "Aggressive: full verification + annotation + PDTools workflow",
	},
	ModeStealth: {
		VerifyPorts: false, Annotate: false, CrossVerify: false,
		UsePDTools: false, Timeout: 30 * time.Second,
		Description: "Stealth: minimal footprint, single engine, no verification",
	},
}

// GetModeConfig returns the configuration for a query mode
func GetModeConfig(mode QueryMode) ModeConfig {
	if config, ok := DefaultModeConfigs[mode]; ok {
		return config
	}
	return DefaultModeConfigs[ModePassive]
}
