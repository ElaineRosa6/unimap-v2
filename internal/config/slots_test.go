package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeTempConfig 把一段 YAML 落到临时目录，交给 Manager.Load 走完整加载路径。
func writeTempConfig(t *testing.T, document string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}
	return path
}

// api_key 单值是语法糖：它等价于列表里的第一项，两者同时出现时按"legacy 在前、
// 列表依次在后"读取，谁也没被另一个顶掉。
func TestResolveSlotsTreatsLegacyKeyAsFirstSlot(t *testing.T) {
	slots := ResolveSlots("fofa", "legacy-key", "user@example.test", "org-legacy", []Credential{
		{APIKey: "second-key", Email: "user@example.test"},
		{ID: "named", APIKey: "third-key", Account: "team-a", QuotaGroup: "org-a"},
	})

	require.Len(t, slots, 3)
	assert.Equal(t, Slot{ID: "fofa#legacy", APIKey: "legacy-key", Email: "user@example.test", QuotaGroup: "org-legacy"}, slots[0])
	assert.Equal(t, "fofa#0", slots[1].ID, "没写 id 的槽位按序号生成，跨重启稳定")
	assert.Equal(t, "second-key", slots[1].APIKey)
	assert.Equal(t, Slot{ID: "named", APIKey: "third-key", Email: "", Account: "team-a", QuotaGroup: "org-a"}, slots[2])
}

// 没有 api_key 时列表就是全部槽位；空槽位被丢掉，而不是被当成"第一把 Key"。
func TestResolveSlotsDropsEmptySlots(t *testing.T) {
	slots := ResolveSlots("github", "", "", "", []Credential{
		{ID: "gh-a", APIKey: "a"},
		{ID: "empty", APIKey: ""},
		{APIKey: "b"},
	})

	require.Len(t, slots, 2)
	assert.Equal(t, "gh-a", slots[0].ID)
	assert.Equal(t, "github#2", slots[1].ID, "序号按原始下标算，去掉空槽位不影响其他槽位的 id")
}

// 三条新集成与老引擎走同一条解析规则：这里用它们各自的集成名跑一遍，防止有人
// 在别处又实现一份。
func TestResolveSlotsIsSharedByEveryIntegration(t *testing.T) {
	for _, integration := range []string{"censys", "daydaymap", "github", "fengniao"} {
		t.Run(integration, func(t *testing.T) {
			slots := ResolveSlots(integration, "primary", "", "", nil)
			require.Len(t, slots, 1)
			assert.Equal(t, integration+"#legacy", slots[0].ID)
		})
	}
}

// 启用但没有凭据是配置残缺：必须在启动时被拒绝，而不是运行到查询才发现。
func TestValidate_NewIntegrationsRequireCredential(t *testing.T) {
	mutations := map[string]func(*Config){
		"censys":    func(cfg *Config) { cfg.Censys.Enabled = true },
		"daydaymap": func(cfg *Config) { cfg.DayDayMap.Enabled = true },
		"github":    func(cfg *Config) { cfg.GitHub.Enabled = true },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			err := validateWith(t, mutate)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "api_key not set")
		})
	}
}

// 列表里有凭据时 api_key 可以为空——与空间搜索引擎同一条规则。
func TestValidate_NewIntegrationsAcceptListedCredentialsOnly(t *testing.T) {
	mutations := map[string]func(*Config){
		"censys": func(cfg *Config) {
			cfg.Censys.Enabled = true
			cfg.Censys.Credentials = []Credential{{APIKey: "pat"}}
		},
		"daydaymap": func(cfg *Config) {
			cfg.DayDayMap.Enabled = true
			cfg.DayDayMap.Credentials = []Credential{{APIKey: "key"}}
		},
		"github": func(cfg *Config) {
			cfg.GitHub.Enabled = true
			cfg.GitHub.Credentials = []Credential{{APIKey: "token-a"}, {APIKey: "token-b"}}
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, validateWith(t, mutate))
		})
	}
}

// 槽位 id 重复会让"哪把 Key 正在冷却"无从回答，新集成也不例外。
func TestValidate_NewIntegrationsRejectDuplicateIDs(t *testing.T) {
	err := validateWith(t, func(cfg *Config) {
		cfg.GitHub.Enabled = true
		cfg.GitHub.Credentials = []Credential{{ID: "same", APIKey: "a"}, {ID: "same", APIKey: "b"}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate id")
}

// YAML 里的三段必须真的被读进来：结构体缺字段时 yaml 会静默忽略整段，那正是
// 上一轮"配置写了但代码看不到"的成因。
func TestNewIntegrationsAreParsedFromYAML(t *testing.T) {
	document := `
censys:
  enabled: true
  base_url: "https://api.platform.censys.io"
  api_key: "pat"
  timeout: 30
daydaymap:
  enabled: true
  base_url: "https://www.daydaymap.com"
  api_key: "key"
  qps: 3
github:
  enabled: true
  base_url: "https://api.github.com"
  api_key: "token"
  credentials:
    - id: "github#second"
      api_key: "token-2"
      account: "second"
`
	path := writeTempConfig(t, document)
	manager := NewManager(path)
	require.NoError(t, manager.Load())
	loaded := manager.GetConfig()
	require.NotNil(t, loaded)

	assert.True(t, loaded.Censys.Enabled)
	assert.Equal(t, "https://api.platform.censys.io", loaded.Censys.BaseURL)
	assert.Equal(t, "pat", loaded.Censys.APIKey)
	assert.Equal(t, 30, loaded.Censys.Timeout)

	assert.True(t, loaded.DayDayMap.Enabled)
	assert.Equal(t, 3, loaded.DayDayMap.QPS)
	assert.Equal(t, 30, loaded.DayDayMap.Timeout, "未写 timeout 时用默认值")

	require.Len(t, loaded.GitHub.Credentials, 1)
	assert.Equal(t, "github#second", loaded.GitHub.Credentials[0].ID)
	assert.Equal(t, "token-2", loaded.GitHub.Credentials[0].APIKey)
}
