// Package health 定义可选组件健康状态的统一词汇。
//
// 可选组件（ICP、PDTools）只有四种真实处境：没启用、启用了但依赖不满足、
// 本地就绪、本地检查发现错误。此外还有一个诚实的第五种：本地就绪但没有
// 运行时证据——ICP 指向的远端是否真的可用，只有真实查询才能证明，而普通
// 健康检查不允许发起这种调用（它可能消耗真实额度）。
//
// 本包只承载词汇和数据结构，不做任何探测。
package health

// State 是组件或单个工具的就绪状态。
type State string

const (
	// StateDisabled 未启用：配置里关闭了，不参与任何调用。
	StateDisabled State = "disabled"
	// StateMissingDependency 缺依赖：已启用，但依赖不满足（二进制不在 PATH、
	// 上游地址未配置）。
	StateMissingDependency State = "missing_dependency"
	// StateReady 本地就绪：配置完整且本地检查通过。
	StateReady State = "ready"
	// StatePartial 部分就绪：同一组件里部分工具就绪、部分缺依赖。
	// 它同时回答"整个组件不可用"和"单个工具不可用"的区别。
	StatePartial State = "partial"
	// StateError 运行错误：本地检查得到确定的失败原因。
	StateError State = "error"
	// StateUnverified 未验证：本地就绪，但没有运行时证据（上游未探测）。
	StateUnverified State = "unverified"
)

// Tool 是组件内单个工具的本地状态。
type Tool struct {
	State      State  `json:"state"`
	BinaryPath string `json:"binary_path,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// Component 是一个可选组件的健康快照。
type Component struct {
	State  State           `json:"state"`
	Detail string          `json:"detail,omitempty"`
	Tools  map[string]Tool `json:"tools,omitempty"`
}

// Usable 表示该组件在当前进程里能被调用。未启用、缺依赖和运行错误都不是
// "可用"；部分就绪算可用，因为调用方至少有一个工具能跑。
func (c Component) Usable() bool {
	switch c.State {
	case StateReady, StatePartial, StateUnverified:
		return true
	default:
		return false
	}
}
