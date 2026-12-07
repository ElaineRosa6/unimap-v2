package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validateWith(t *testing.T, mutate func(*Config)) error {
	t.Helper()
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)
	mutate(&cfg)
	return mgr.validate(&cfg)
}

// 列表里的每一项都必须真的带 Key：空槽位会被运行期静默丢掉，看起来像"这台引擎
// 认证失败"，实际上是配置写漏了。
func TestValidate_CredentialsListRequiresAPIKey(t *testing.T) {
	err := validateWith(t, func(cfg *Config) {
		cfg.Engines.Hunter.Enabled = true
		cfg.Engines.Hunter.APIKey = "legacy-key"
		cfg.Engines.Hunter.Credentials = []Credential{{APIKey: "second"}, {APIKey: "  "}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "credentials[1]")
	assert.Contains(t, err.Error(), "api_key")
}

// 重复的槽位 id 会让"哪把 Key 正在冷却"无从回答，必须在加载时就拒绝。
func TestValidate_CredentialsListRejectsDuplicateIDs(t *testing.T) {
	err := validateWith(t, func(cfg *Config) {
		cfg.Engines.Hunter.Enabled = true
		cfg.Engines.Hunter.APIKey = "legacy-key"
		cfg.Engines.Hunter.Credentials = []Credential{{ID: "same", APIKey: "a"}, {ID: "same", APIKey: "b"}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate id")

	// 列表里显式占用 legacy 槽位 id 同样算重复：那个槽位是旧接口约定要改的地方。
	err = validateWith(t, func(cfg *Config) {
		cfg.Engines.Hunter.Enabled = true
		cfg.Engines.Hunter.APIKey = "legacy-key"
		cfg.Engines.Hunter.Credentials = []Credential{{ID: "hunter#legacy", APIKey: "a"}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate id")
}

// 有凭据列表时 api_key 可以为空：池子里的成员能完成查询。两者都没有才是残缺。
func TestValidate_FofaAcceptsListedCredentialsWithoutLegacyKey(t *testing.T) {
	err := validateWith(t, func(cfg *Config) {
		cfg.Engines.Fofa.Enabled = true
		cfg.Engines.Fofa.BaseURL = "https://fofa.info"
		cfg.Engines.Fofa.Credentials = []Credential{{APIKey: "listed-key", Email: "user@example.test"}}
	})
	assert.NoError(t, err)

	// 还没有任何凭据才是残缺。
	err = validateWith(t, func(cfg *Config) {
		cfg.Engines.Fofa.Enabled = true
		cfg.Engines.Fofa.BaseURL = "https://fofa.info"
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "api_key")

	// 官方端点要求每一项都带邮箱，列表成员也不例外。
	err = validateWith(t, func(cfg *Config) {
		cfg.Engines.Fofa.Enabled = true
		cfg.Engines.Fofa.BaseURL = "https://fofa.info"
		cfg.Engines.Fofa.Credentials = []Credential{{APIKey: "listed-key"}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires email")
}

// 列表成员里的环境变量也要解析，否则"第二把 Key 放进环境变量"会成为配置里唯一
// 做不到的事。槽位 id 是标识而不是密钥，保持原样。
func TestResolveEnv_ExpandsCredentialListValues(t *testing.T) {
	t.Setenv("UNIMAP_TEST_SECOND_KEY", "second-secret")
	t.Setenv("UNIMAP_TEST_QUOTA_GROUP", "org-a")

	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	cfg := &Config{}
	cfg.Engines.Fofa.Credentials = []Credential{{
		ID:         "${UNIMAP_TEST_QUOTA_GROUP}",
		APIKey:     "${UNIMAP_TEST_SECOND_KEY}",
		Email:      "$UNIMAP_TEST_SECOND_KEY",
		QuotaGroup: "${UNIMAP_TEST_QUOTA_GROUP}",
	}}
	mgr.resolveEnv(cfg)

	require.Len(t, cfg.Engines.Fofa.Credentials, 1)
	assert.Equal(t, "second-secret", cfg.Engines.Fofa.Credentials[0].APIKey)
	assert.Equal(t, "second-secret", cfg.Engines.Fofa.Credentials[0].Email)
	assert.Equal(t, "org-a", cfg.Engines.Fofa.Credentials[0].QuotaGroup)
	assert.Equal(t, "${UNIMAP_TEST_QUOTA_GROUP}", cfg.Engines.Fofa.Credentials[0].ID)
}

// 后加的三个轻量集成必须和五台空间引擎一样解析环境变量：少一处，配置里写
// ${GITHUB_TOKEN} 就会被当成一把真的 Key 送去上游，换回一个 401。
func TestResolveEnv_CoversTheLightweightIntegrations(t *testing.T) {
	t.Setenv("UNIMAP_TEST_LIGHT_KEY", "light-secret")

	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	cfg := &Config{}
	cfg.Censys.APIKey = "${UNIMAP_TEST_LIGHT_KEY}"
	cfg.DayDayMap.APIKey = "$UNIMAP_TEST_LIGHT_KEY"
	cfg.GitHub.APIKey = "${UNIMAP_TEST_LIGHT_KEY}"
	cfg.Censys.Credentials = []Credential{{APIKey: "${UNIMAP_TEST_LIGHT_KEY}"}}
	cfg.DayDayMap.Credentials = []Credential{{APIKey: "${UNIMAP_TEST_LIGHT_KEY}"}}
	cfg.GitHub.Credentials = []Credential{{APIKey: "${UNIMAP_TEST_LIGHT_KEY}"}}

	mgr.resolveEnv(cfg)

	assert.Equal(t, "light-secret", cfg.Censys.APIKey)
	assert.Equal(t, "light-secret", cfg.DayDayMap.APIKey)
	assert.Equal(t, "light-secret", cfg.GitHub.APIKey)
	for name, credentials := range map[string][]Credential{
		"censys":    cfg.Censys.Credentials,
		"daydaymap": cfg.DayDayMap.Credentials,
		"github":    cfg.GitHub.Credentials,
	} {
		require.Len(t, credentials, 1)
		assert.Equal(t, "light-secret", credentials[0].APIKey, "%s 的凭据列表没解析环境变量", name)
	}
}
