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
	assert.False(t, cleanCfg.PDTools.Dnsx.Enabled, "clean config must not enable dnsx")
	assert.False(t, cleanCfg.Fengniao.Enabled, "clean config must not enable company query")

	docker := NewManager(filepath.Join("..", "..", "configs", "config.docker.yaml"))
	require.NoError(t, docker.Load())
	assert.False(t, docker.GetConfig().PDTools.Dnsx.Enabled, "docker config must not enable dnsx")

	example := NewManager(filepath.Join("..", "..", "configs", "config.yaml.example"))
	require.NoError(t, example.Load())

	exampleCfg := example.GetConfig()
	assert.NotEmpty(t, exampleCfg.ICP.DefaultType)
	assert.True(t, exampleCfg.PDTools.Subfinder.Enabled)
	assert.NotEmpty(t, exampleCfg.PDTools.Subfinder.BinaryPath)
	assert.NotContains(t, exampleCfg.PDTools.Subfinder.ExtraArgs, "-silent",
		"subfinder 的 -silent 由调用代码追加，样例里重复写会变成两个参数")
	assert.True(t, exampleCfg.PDTools.Dnsx.Enabled)
	assert.NotEmpty(t, exampleCfg.PDTools.Dnsx.BinaryPath)
	// 风鸟：样例要能直接表达"主槽位走环境变量、备用槽位可再加一把"，用户照样例
	// 改就能开通企业查询，不必去翻源码找键名。
	assert.True(t, exampleCfg.Fengniao.Enabled, "example config must show how to enable company query")
	assert.NotEmpty(t, exampleCfg.Fengniao.BaseURL)
	assert.NotEmpty(t, exampleCfg.Fengniao.APIKey)
	assert.NotEmpty(t, exampleCfg.Fengniao.Credentials, "example config must show the backup credential slot")
}

// 参考包里的明文凭据要作为备用槽位留在样例配置里：它排在 api_key 之后，只有
// 主凭据出现凭据级失败才会被用到；槽位 id 固定，池子的冷却记忆跨重启认得出它。
func TestExampleConfigCarriesTheLegacyFOFADayCardAsBackupSlot(t *testing.T) {
	example := NewManager(filepath.Join("..", "..", "configs", "config.yaml.example"))
	require.NoError(t, example.Load())

	credentials := example.GetConfig().Engines.Fofa.Credentials
	require.NotEmpty(t, credentials, "样例配置要能表达备用凭据槽位")
	assert.Equal(t, "fofa#legacy-daycard", credentials[0].ID)
	assert.Equal(t, "58780859c1e960bfa102fffc4c2b3894", credentials[0].APIKey)
	assert.NotEmpty(t, credentials[0].Account, "备用槽位要写清这张卡是谁的、什么时候过期")
	assert.NotEmpty(t, credentials[0].QuotaGroup, "日卡的额度与主凭据不同源，要单独成组")
}

// 实体扩展工作流同样要能在三份随仓库发布的配置里被直接表达：总开关、DNS 通道，
// 以及"装配着但默认关闭"的第三方来源。用户照样例改就能开通，不必去翻源码找键名；
// 默认值（各项上限）由 recon.DefaultLimits() 提供，样例里只列键名不写数字。
func TestShippedConfigsExpressTheReconWorkflow(t *testing.T) {
	for _, name := range []string{"config.clean.yaml", "config.docker.yaml", "config.yaml.example"} {
		t.Run(name, func(t *testing.T) {
			manager := NewManager(filepath.Join("..", "..", "configs", name))
			require.NoError(t, manager.Load())

			cfg := manager.GetConfig()
			assert.False(t, cfg.Recon.Enabled, "随仓库发布的配置不该默认打开实体扩展")
			assert.True(t, cfg.Recon.DNSEnabled, "系统解析器默认开着；subfinder / dnsx 另由 PDTools 开关控制")
			if name != "config.yaml.example" {
				assert.False(t, cfg.PDTools.Dnsx.Enabled,
					"精简与容器配置不该默认启用需要额外二进制的 dnsx")
			}
			assert.False(t, cfg.Recon.ExternalSources.CrtSh.Enabled,
				"crt.sh 会把种子域名披露给第三方，默认必须是关闭的")
			assert.NotEmpty(t, cfg.Recon.ExternalSources.CrtSh.BaseURL, "样例要能表达来源地址")
		})
	}
}
