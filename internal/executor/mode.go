package executor

import "time"

// QueryMode defines how queries are executed
type QueryMode string

const (
	// ModeComprehensive queries all authenticated engines
	ModeComprehensive QueryMode = "comprehensive"
	// ModeSelective queries only specified engines
	ModeSelective QueryMode = "selective"
)

// ModeConfig holds configuration for each query mode
type ModeConfig struct {
	MinEngines  int           // Minimum number of engines (0 = all in comprehensive)
	CrossVerify bool          // Whether cross-validation is required
	Timeout     time.Duration // Query timeout
}

// DefaultModeConfigs holds default configurations for each mode
var DefaultModeConfigs = map[QueryMode]ModeConfig{
	ModeComprehensive: {
		MinEngines:  0,
		CrossVerify: true,
		Timeout:     120 * time.Second,
	},
	ModeSelective: {
		MinEngines:  1,
		CrossVerify: false,
		Timeout:     30 * time.Second,
	},
}

// GetModeConfig returns the configuration for a query mode
func GetModeConfig(mode QueryMode) ModeConfig {
	if config, ok := DefaultModeConfigs[mode]; ok {
		return config
	}
	return DefaultModeConfigs[ModeSelective]
}
