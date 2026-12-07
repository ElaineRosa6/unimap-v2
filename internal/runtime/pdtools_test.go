package runtime_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
)

// allPDToolNames 是管理器支持的八个工具。装配漏一个的后果是那个工具在配置面上
// 永远开不了：写进去也不生效，比没有这个旋钮更难发现。
var allPDToolNames = []string{
	"subfinder", "naabu", "httpx", "nuclei", "dnsx", "tlsx", "mapcidr", "cdncheck",
}

// TestBuildPDToolsManagerWiresEveryTool 逐个工具证明配置真的接到了管理器上：
// 配了就绪路径会去 LookPath 配的那个 binary_path（不存在时报 missing_dependency
// 并带上路径），没配就是 disabled。只看"管理器非空"的话，四个新工具漏装配也发现
// 不了——它们在不存在的二进制上报 disabled，看起来和"没启用"一模一样。
func TestBuildPDToolsManagerWiresEveryTool(t *testing.T) {
	cfg := &config.Config{}
	cfg.PDTools.Subfinder.Enabled = true
	cfg.PDTools.Subfinder.BinaryPath = "/nonexistent/bin/subfinder"
	cfg.PDTools.Subfinder.Timeout = 111
	cfg.PDTools.Dnsx.Enabled = true
	cfg.PDTools.Dnsx.BinaryPath = "/nonexistent/bin/dnsx"
	cfg.PDTools.Dnsx.Timeout = 222
	cfg.PDTools.Dnsx.ExtraArgs = []string{"-silent"}
	cfg.PDTools.Tlsx.Enabled = true
	cfg.PDTools.Tlsx.BinaryPath = "/nonexistent/bin/tlsx"
	cfg.PDTools.Mapcidr.Enabled = true
	cfg.PDTools.Mapcidr.BinaryPath = "/nonexistent/bin/mapcidr"
	cfg.PDTools.Cdncheck.Enabled = true
	cfg.PDTools.Cdncheck.BinaryPath = "/nonexistent/bin/cdncheck"

	status := skillruntime.BuildPDToolsManager(cfg).Status()
	require.Len(t, status.Tools, len(allPDToolNames), "八个工具都要出现在状态里")

	for _, name := range allPDToolNames {
		entry, ok := status.Tools[name]
		require.True(t, ok, "工具 %s 没有出现在 PDTools 状态里", name)
		switch name {
		case "subfinder", "dnsx", "tlsx", "mapcidr", "cdncheck":
			assert.Equal(t, health.StateMissingDependency, entry.State,
				"工具 %s 配了一个不存在的二进制，必须报 missing_dependency", name)
			assert.Equal(t, "/nonexistent/bin/"+name, entry.BinaryPath,
				"工具 %s 的 binary_path 没有从配置传下来", name)
		default:
			assert.Equal(t, health.StateDisabled, entry.State, "没配的工具 %s 应该报 disabled", name)
		}
	}
}

// TestBuildPDToolsManagerNilConfigDisablesEverything 是 nil 配置的对照：每个工具
// 都是 disabled，而不是崩溃或者默认全开。
func TestBuildPDToolsManagerNilConfigDisablesEverything(t *testing.T) {
	status := skillruntime.BuildPDToolsManager(nil).Status()

	require.Len(t, status.Tools, len(allPDToolNames))
	for _, name := range allPDToolNames {
		assert.Equal(t, health.StateDisabled, status.Tools[name].State, "工具 %s", name)
	}
	assert.Equal(t, health.StateDisabled, status.State)
}
