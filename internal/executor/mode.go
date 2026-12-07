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
	VerifyPorts bool          // Whether to verify port liveness
	Annotate    bool          // Whether to run annotation engine
	UsePDTools  bool          // Whether to run PDTools workflow
	Timeout     time.Duration // Query timeout
	Description string        // Human-readable description
}

// DefaultPDToolsEnrichMaxTargets 是 aggressive 模式 PDTools 富化默认只处理的目标
// 数。富化是每个目标一次外部进程调用（subfinder 对单个域跑一遍），全量富化会把
// 整轮预算耗在枚举上，所以默认只取前几个；要更多由 system.pdtools_enrich_max_targets
// 显式给。
const DefaultPDToolsEnrichMaxTargets = 3

// DefaultModeConfigs holds default configurations for each mode
var DefaultModeConfigs = map[QueryMode]ModeConfig{
	ModePassive: {
		VerifyPorts: false, Annotate: false,
		UsePDTools: false, Timeout: 60 * time.Second,
		Description: "Passive: engine queries only, no active scanning",
	},
	ModeActive: {
		VerifyPorts: true, Annotate: true,
		UsePDTools: false, Timeout: 120 * time.Second,
		Description: "Active: engine queries + port verification + annotation",
	},
	ModeAggressive: {
		VerifyPorts: true, Annotate: true,
		UsePDTools: true, Timeout: 300 * time.Second,
		Description: "Aggressive: port verification + annotation + PDTools workflow",
	},
	ModeStealth: {
		VerifyPorts: false, Annotate: false,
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

// DefaultModeTimeouts 返回四种模式各自的内置整轮超时。它是 ConfiguredModeTimeouts
// 的对照：装配方一个都没配时用这份，配了哪几种就覆盖哪几种。
func DefaultModeTimeouts() map[QueryMode]time.Duration {
	timeouts := make(map[QueryMode]time.Duration, len(DefaultModeConfigs))
	for mode, config := range DefaultModeConfigs {
		timeouts[mode] = config.Timeout
	}
	return timeouts
}
