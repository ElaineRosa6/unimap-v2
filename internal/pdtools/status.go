package pdtools

import (
	"fmt"
	"os/exec"

	"github.com/ElaineRosa6/unimap-v2/internal/health"
)

// Status 报告 PDTools 组件的本地就绪情况：逐个工具查二进制是否在 PATH 中。
//
// 这里只做 LookPath，不执行任何工具、不访问网络、不探测版本——健康检查要能
// 被高频调用。版本探测留给 CLI 的 tools 子命令。
func (m *Manager) Status() health.Component {
	if m == nil {
		return health.Component{State: health.StateError, Detail: "pdtools manager is not initialized"}
	}

	tools := make(map[string]health.Tool, len(allTools))
	enabled, ready, missing := 0, 0, 0

	for _, tool := range allTools {
		entry := health.Tool{}
		cfg := m.getToolConfig(tool)
		if cfg == nil || !cfg.Enabled {
			entry.State = health.StateDisabled
			tools[string(tool)] = entry
			continue
		}

		binary := cfg.BinaryPath
		if binary == "" {
			binary = string(tool)
		}
		enabled++

		path, err := exec.LookPath(binary)
		if err != nil {
			missing++
			entry.State = health.StateMissingDependency
			entry.BinaryPath = binary
			entry.Detail = fmt.Sprintf("binary %q not found in PATH", binary)
		} else {
			ready++
			entry.State = health.StateReady
			entry.BinaryPath = path
		}
		tools[string(tool)] = entry
	}

	component := health.Component{Tools: tools}
	switch {
	case enabled == 0:
		component.State = health.StateDisabled
		component.Detail = "no PD tool is enabled in the pdtools configuration"
	case ready == 0:
		component.State = health.StateMissingDependency
		component.Detail = fmt.Sprintf("%d enabled tool(s), none found in PATH", enabled)
	case missing > 0:
		component.State = health.StatePartial
		component.Detail = fmt.Sprintf("%d/%d enabled tool(s) ready", ready, enabled)
	default:
		component.State = health.StateReady
		component.Detail = fmt.Sprintf("%d/%d enabled tool(s) ready", ready, enabled)
	}
	return component
}
