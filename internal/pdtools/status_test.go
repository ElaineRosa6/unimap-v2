package pdtools

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBinary 造一个真实存在的可执行文件，避免用例依赖开发机上是否装了工具。
func fakeBinary(t *testing.T, name string) string {
	t.Helper()

	file := name
	if runtime.GOOS == "windows" {
		file += ".exe"
	}
	path := filepath.Join(t.TempDir(), file)
	require.NoError(t, os.WriteFile(path, []byte("stub"), 0o755))
	return path
}

func TestStatusReportsDisabledWhenNoToolIsEnabled(t *testing.T) {
	status := NewManager(ToolsConfig{}).Status()

	assert.Equal(t, health.StateDisabled, status.State)
	assert.False(t, status.Usable())
	assert.Len(t, status.Tools, len(allTools))
	for name, tool := range status.Tools {
		assert.Equal(t, health.StateDisabled, tool.State, "tool %s", name)
	}
}

func TestStatusReportsReadyWhenEveryEnabledToolIsPresent(t *testing.T) {
	status := NewManager(ToolsConfig{
		Subfinder: ToolConfig{Enabled: true, BinaryPath: fakeBinary(t, "subfinder")},
	}).Status()

	assert.Equal(t, health.StateReady, status.State)
	assert.True(t, status.Usable())
	assert.Equal(t, health.StateReady, status.Tools["subfinder"].State)
	// 没启用的工具保持 disabled，不会被算进"缺依赖"。
	assert.Equal(t, health.StateDisabled, status.Tools["naabu"].State)
}

func TestStatusReportsMissingDependencyWhenNothingIsInstalled(t *testing.T) {
	status := NewManager(ToolsConfig{
		Nuclei: ToolConfig{Enabled: true, BinaryPath: "unimap-not-installed-pdtool"},
	}).Status()

	assert.Equal(t, health.StateMissingDependency, status.State)
	assert.False(t, status.Usable())
	assert.Contains(t, status.Tools["nuclei"].Detail, "not found in PATH")
}

// 单个工具缺失不等于整个组件不可用：剩余工具照常可用，状态是 partial。
func TestStatusReportsPartialWhenOnlySomeToolsAreReady(t *testing.T) {
	status := NewManager(ToolsConfig{
		Subfinder: ToolConfig{Enabled: true, BinaryPath: fakeBinary(t, "subfinder")},
		Naabu:     ToolConfig{Enabled: true, BinaryPath: "unimap-not-installed-pdtool"},
	}).Status()

	assert.Equal(t, health.StatePartial, status.State)
	assert.True(t, status.Usable())
	assert.Contains(t, status.Detail, "1/2")
	assert.Equal(t, health.StateReady, status.Tools["subfinder"].State)
	assert.Equal(t, health.StateMissingDependency, status.Tools["naabu"].State)
}

func TestStatusFallsBackToToolNameWhenBinaryPathIsEmpty(t *testing.T) {
	status := NewManager(ToolsConfig{
		Uncover: ToolConfig{Enabled: true},
	}).Status()

	// 不依赖 PATH 里是否真的有 uncover：要么 ready，要么 missing，但绝不能是
	// disabled 或 error——空 binary_path 应该退化成工具名，而不是"未配置"。
	assert.Contains(t, []health.State{health.StateReady, health.StateMissingDependency}, status.Tools["uncover"].State)
}

func TestStatusOnNilManagerIsErrorNotUsable(t *testing.T) {
	var manager *Manager

	status := manager.Status()

	assert.Equal(t, health.StateError, status.State)
	assert.False(t, status.Usable())
}
