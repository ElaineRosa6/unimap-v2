package pdtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 启用了但二进制不在 PATH 时，调用必须给出明确的失败结果，而不是 panic 或
// 假装成功。
func TestRunToolFailsCleanlyWhenBinaryIsMissing(t *testing.T) {
	manager := NewManager(ToolsConfig{
		Subfinder: ToolConfig{Enabled: true, BinaryPath: "unimap-not-installed-pdtool", Timeout: 5},
	})

	result, err := manager.RunTool(context.Background(), ToolSubfinder, []string{"-d", "example.com"})

	require.Error(t, err)
	require.NotNil(t, result)
	assert.Equal(t, ToolSubfinder, result.Tool)
	assert.NotEmpty(t, result.Error)
}

// 未启用的工具必须在执行前就被挡住，不能因为二进制恰好存在就放行。
func TestRunToolRejectsDisabledTool(t *testing.T) {
	manager := NewManager(ToolsConfig{})

	_, err := manager.RunTool(context.Background(), ToolNuclei, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not enabled")
}
