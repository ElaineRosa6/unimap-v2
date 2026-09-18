package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 三份随仓库发布的配置必须都能加载并通过校验：新用户第一次启动走到的就是
// 它们，语法错误或残留的已删键会把首次启动直接变成失败。
func TestShippedConfigsLoadAndValidate(t *testing.T) {
	for _, name := range []string{"config.clean.yaml", "config.docker.yaml", "config.yaml.example"} {
		t.Run(name, func(t *testing.T) {
			manager := NewManager(filepath.Join("..", "..", "configs", name))

			require.NoError(t, manager.Load())
			require.NotNil(t, manager.GetConfig())
		})
	}
}

// 可选组件要能在样例里被直接表达：ICP 有开关、上游地址和默认类型，PDTools
// 逐工具开关。用户照样例改就能开通，不必去翻源码找键名。
func TestShippedConfigsExpressOptionalComponents(t *testing.T) {
	clean := NewManager(filepath.Join("..", "..", "configs", "config.clean.yaml"))
	require.NoError(t, clean.Load())

	cleanCfg := clean.GetConfig()
	assert.False(t, cleanCfg.ICP.Enabled, "clean config must not enable ICP")
	assert.Equal(t, "web", cleanCfg.ICP.DefaultType)
	assert.False(t, cleanCfg.PDTools.Subfinder.Enabled, "clean config must not enable PD tools")

	example := NewManager(filepath.Join("..", "..", "configs", "config.yaml.example"))
	require.NoError(t, example.Load())

	exampleCfg := example.GetConfig()
	assert.NotEmpty(t, exampleCfg.ICP.DefaultType)
	assert.True(t, exampleCfg.PDTools.Subfinder.Enabled)
	assert.NotEmpty(t, exampleCfg.PDTools.Subfinder.BinaryPath)
}
