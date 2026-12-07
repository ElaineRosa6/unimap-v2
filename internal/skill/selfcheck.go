package skill

import (
	"context"

	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
)

// SelfCheckSource 提供一次自检需要的本地事实快照。抽成函数而不是结构体，是为了
// 每次调用都取一份新的：凭据的冷却状态是活的，缓存一份旧快照只会给出过期结论。
type SelfCheckSource func(ctx context.Context) selfcheck.Snapshot

// SelfCheckSkill 回答"我现在能做什么、缺什么、怎么补"。判定与渲染都在
// internal/selfcheck，这里只是 MCP/REST 出口。
type SelfCheckSkill struct {
	source SelfCheckSource
}

// selfCheckDescription 写清三层各看什么、看不到什么，以及"自检不发上游请求"这条
// 边界：否则调用方会把 unverified 读成"已通过"，或者以为自检能证明上游可用。
const selfCheckDescription = "Report what this deployment can do right now, what is missing and how to fix it, in three layers that all use the same state vocabulary (disabled / missing_dependency / ready / partial / error / unverified). Host layer: whether the calling agent has a search capability, a browser and file access. That layer can only come from the MCP initialize handshake (clientInfo and the capabilities the client declares); when it is not visible the layer is reported as unverified rather than guessed, because the server cannot discover it by itself. Service layer: whether the configuration loaded, which engines and integrations are wired and with how many credential slots, each credential's local state (usable / cooling / exhausted), whether the browser profile and the PDTools binaries exist, and which skills are registered. Upstream layer: only what can be judged locally (are credentials configured, is the address a valid http(s) URL) - this check never calls an upstream, because a health check must not spend paid quota: a capability that is configured but unproven is unverified, never ready. Two host pitfalls get their own items and their own remedies, because from the outside they look identical: a server whose handshake finished after the client froze its tool snapshot (connected, listed, but the tools never reach the model - raise mcp_optional_startup_grace_ms and restart the session), and a tool that exists but is blocked by the client's approval policy (\"MCP tool call requires approval, but approval policy is never\" - set default_tools_approval_mode = \"approve\" for a read-only server). Every missing item carries a fix, nothing is auto-repaired, and the check reads no credential value: credential slots are reported by id and state only."

func NewSelfCheckSkill(source SelfCheckSource) *SelfCheckSkill {
	return &SelfCheckSkill{source: source}
}

func (s *SelfCheckSkill) Name() string {
	return "self_check"
}

func (s *SelfCheckSkill) Description() string {
	return selfCheckDescription
}

func (s *SelfCheckSkill) Version() string {
	return "1.0.0"
}

// Execute 不接受任何参数：自检要么看到本地事实，要么没有；给它参数只会让"缺什么"
// 变成调用方的猜测。
func (s *SelfCheckSkill) Execute(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	if s.source == nil {
		return nil, &SkillError{
			Code:    "SELF_CHECK_UNAVAILABLE",
			Message: "self-check source is not configured",
		}
	}
	return selfcheck.Collect(s.source(ctx)), nil
}

func (s *SelfCheckSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "self_check",
		Description: selfCheckDescription,
		Returns: ReturnSchema{
			Type:        "object",
			Description: "One report shared by this tool and `unimap-cli doctor`. ready is false when any item is missing_dependency or error; unverified (locally fine, never proven against an upstream), partial (some sub-items unavailable, e.g. a cooling credential) and disabled (deliberately off) do not make it false. Read summary first: it states what can be used right now, then items carries one entry per check with its own fix. A missing item always has a fix; ready and unverified items have none. Values are local observations only: nothing here proves an upstream is reachable.",
			Required:    []string{"checked_at", "ready", "summary", "items"},
			Properties: map[string]interface{}{
				"checked_at": scalarProp("string", "When this check ran (RFC3339)"),
				"ready":      scalarProp("boolean", "False when any item is missing_dependency or error"),
				"summary":    stringListProp("The first thing to read: which integrations can send requests, which are configured but not wired, which skills are registered, and the names of the missing items"),
				"items":      arrayProp("One entry per check, in host / service / upstream order", selfCheckItemSchema()),
				"not_ready":  stringListProp("Names of the items that count as missing, in the same order as items; empty when ready is true"),
			},
		},
	}
}

func (s *SelfCheckSkill) IsEnabled() bool {
	return true
}

// selfCheckItemSchema 逐字段写清一条结论的结构：state 是共享词汇，tools 是状态
// 背后的细分项（每把凭据、每个二进制），fix 只说"要改什么"。
func selfCheckItemSchema() map[string]interface{} {
	return objectProp(
		"One check result. state uses the shared vocabulary: disabled (deliberately off), missing_dependency, ready, partial, error, unverified (locally fine, never proven against the upstream). tools carries the per-credential or per-binary detail behind the item state. fix is present for every missing item and absent for ready/unverified ones",
		[]string{"name", "layer", "state"},
		map[string]interface{}{
			"name":   scalarProp("string", "Stable item name, e.g. service.engines or host.tool_visibility; cite it when reporting a gap"),
			"layer":  enumProp("string", "Which layer this item belongs to", "host", "service", "upstream"),
			"state":  selfCheckStateProp("Item state"),
			"detail": scalarProp("string", "What was observed locally, with the reason when something is wrong"),
			"tools": mapProp("Sub-items behind this item state, keyed by name: one per credential slot or per PD tool", objectProp(
				"One sub-item",
				[]string{"state"},
				map[string]interface{}{
					"state":       selfCheckStateProp("Sub-item state"),
					"binary_path": scalarProp("string", "Resolved binary path when this sub-item is a PD tool"),
					"detail":      scalarProp("string", "Why this sub-item is in that state"),
				})),
			"fix": scalarProp("string", "What to change to close the gap; present for every missing item, absent when there is nothing to fix"),
		})
}

func selfCheckStateProp(description string) map[string]interface{} {
	return enumProp("string", description, "disabled", "missing_dependency", "ready", "partial", "error", "unverified")
}
