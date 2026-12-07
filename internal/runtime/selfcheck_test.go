package runtime

import (
	"context"
	"os"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/hostinfo"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSelfCheckSnapshotReportsCredentialsWithoutAnEnabledEngine(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.APIKey = "test-key-not-a-real-credential"

	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{ConfigPath: "configs/config.yaml", Config: cfg}))

	engines := requireSelfCheckItem(t, report, selfcheck.ItemServiceEngines)
	assert.Contains(t, engines.Tools["fofa"].Detail, "fofa.enabled 是 false")
	assert.Contains(t, engines.Tools["fofa"].Detail, "1 把凭据")
	assert.False(t, report.Ready)

	// 未接入的集成由配置直接报出槽位数，但不会有凭据池的运行时状态。
	credentials := requireSelfCheckItem(t, report, selfcheck.ItemServiceCredentials)
	assert.Contains(t, credentials.Detail, "1 把凭据属于当前不参与查询的集成")
}

func TestBuildSelfCheckSnapshotReportsRegisteredEnginesAndTheirSlots(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "test-key-not-a-real-credential"
	// fofa.info 这条通道要求 api_key 与 email 同时存在，适配器才算已认证。
	cfg.Engines.Fofa.Email = "operator@example.test"
	registry := BuildEngineRegistry(cfg)

	snapshot := BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{
		ConfigPath: "configs/config.yaml",
		Config:     cfg,
		Registry:   registry,
	})

	var fofa *selfcheck.Integration
	for index := range snapshot.Integrations {
		if snapshot.Integrations[index].Name == "fofa" {
			fofa = &snapshot.Integrations[index]
		}
	}
	require.NotNil(t, fofa, "五台引擎必须在自检的固定顺序里")
	assert.True(t, fofa.Registered)
	assert.True(t, fofa.Authenticated)
	assert.Equal(t, 1, fofa.CredentialSlots)

	require.Len(t, snapshot.Credentials, 1, "注册成池子的集成必须报出每把凭据的本地状态")
	assert.True(t, snapshot.Credentials[0].Usable)
	assert.NotEmpty(t, snapshot.Credentials[0].ID)

	report := selfcheck.Collect(snapshot)
	assert.Equal(t, health.StateUnverified, requireSelfCheckItem(t, report, selfcheck.ItemServiceEngines).State,
		"配置齐全但没发过真实请求的引擎只能是 unverified")
}

func TestBuildSelfCheckSnapshotReadsHostFactsFromTheMCPContext(t *testing.T) {
	cfg := &config.Config{}
	ctx := hostinfo.With(context.Background(), hostinfo.Info{
		Session:         true,
		ClientName:      "some-agent",
		ClientVersion:   "2.0.0",
		ProtocolVersion: "2025-06-18",
	})

	report := selfcheck.Collect(BuildSelfCheckSnapshot(ctx, SelfCheckInputs{Config: cfg}))
	session := requireSelfCheckItem(t, report, selfcheck.ItemHostSession)
	assert.Equal(t, health.StateReady, session.State)
	assert.Contains(t, session.Detail, "some-agent 2.0.0")
	assert.Contains(t, session.Detail, "2025-06-18")
}

func TestBuildSelfCheckSnapshotWithoutConfigReportsALoadError(t *testing.T) {
	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{ConfigPath: "configs/config.yaml"}))

	configItem := requireSelfCheckItem(t, report, selfcheck.ItemServiceConfig)
	assert.Equal(t, health.StateError, configItem.State)
	assert.Contains(t, configItem.Detail, "配置加载失败")
	assert.NotEmpty(t, configItem.Fix)
	assert.False(t, report.Ready)
}

func TestSelfCheckSkillIsRegisteredAndReadsTheLiveRegistry(t *testing.T) {
	cfg := &config.Config{}
	registry := BuildSkillRegistry(nil, nil, nil, nil, nil, nil, &SelfCheckInputs{ConfigPath: "configs/config.yaml", Config: cfg}, nil, nil, nil)

	skill, err := registry.Get("self_check")
	require.NoError(t, err)

	result, err := skill.Execute(context.Background(), nil)
	require.NoError(t, err)
	report, ok := result.(selfcheck.Report)
	require.True(t, ok, "self_check 的返回值必须是同一份 Report，而不是另造的形状")

	assert.Contains(t, report.Summary[1], "self_check", "技能列表在注册完成后才取，必须包含自己")
	assert.Contains(t, report.Items, requireSelfCheckItem(t, report, selfcheck.ItemServiceSkills))
}

func TestBuildSkillRegistrySkipsSelfCheckWithoutASource(t *testing.T) {
	registry := BuildSkillRegistry(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	_, err := registry.Get("self_check")
	assert.Error(t, err, "没有事实来源就不该注册一个必然报错的工具")
}

func TestOptionalBuildersTolerateNilConfig(t *testing.T) {
	assert.NotNil(t, BuildEngineRegistry(nil))
	assert.NotNil(t, BuildICPClient(nil))
	assert.NotNil(t, BuildFengniaoClient(nil))
	assert.NotNil(t, BuildGitHubClient(nil))
	assert.NotNil(t, BuildBrowserCapturer(nil))
	assert.NotNil(t, BuildPDToolsManager(nil))
}

// GitHub 不进引擎注册表（那是一台"回答资产结果集"的适配器的位置），但它装了
// 客户端与两个工具，所以"已注册"为 true、"有凭据"按实际报——自检不能因为
// 它不在注册表里就报成"配好却没接上"。
func TestBuildSelfCheckSnapshotReportsGitHubAsWiredWithoutAnEngineAdapter(t *testing.T) {
	cfg := &config.Config{}
	cfg.GitHub.Enabled = true
	cfg.GitHub.APIKey = "test-token-not-a-real-credential"
	registry := BuildEngineRegistry(cfg)
	client := BuildGitHubClient(cfg)

	snapshot := BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{
		ConfigPath: "configs/config.yaml",
		Config:     cfg,
		Registry:   registry,
		GitHub:     client,
	})

	var entry *selfcheck.Integration
	for index := range snapshot.Integrations {
		if snapshot.Integrations[index].Name == "github" {
			entry = &snapshot.Integrations[index]
		}
	}
	require.NotNil(t, entry, "github 必须在自检的固定顺序里")
	assert.True(t, entry.Enabled)
	assert.True(t, entry.Registered, "装了客户端与工具就算接进来了")
	assert.True(t, entry.Authenticated)
	assert.Equal(t, 1, entry.CredentialSlots)
	assert.False(t, registry.HasAdapter("github"), "它不是资产引擎，不进注册表")

	require.Len(t, snapshot.Credentials, 1)
	assert.Equal(t, "github", snapshot.Credentials[0].Integration)
	assert.True(t, snapshot.Credentials[0].Usable)

	report := selfcheck.Collect(snapshot)
	engines := requireSelfCheckItem(t, report, selfcheck.ItemServiceEngines)
	assert.Equal(t, health.StateUnverified, engines.Tools["github"].State, "接上了就是未验证，不是缺项")
}

func TestSelfCheckReportsSubfinderAndDNSXAsSeparateLocalChannels(t *testing.T) {
	binary, err := os.Executable()
	require.NoError(t, err)

	cfg := &config.Config{}
	cfg.Recon.Enabled = true
	cfg.Recon.DNSEnabled = true
	cfg.PDTools.Subfinder.Enabled = true
	cfg.PDTools.Subfinder.BinaryPath = binary
	cfg.PDTools.Dnsx.Enabled = true
	cfg.PDTools.Dnsx.BinaryPath = binary

	manager := BuildPDToolsManager(cfg)
	service := BuildReconService(cfg, nil, nil, nil, manager)
	require.NotNil(t, service)

	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{
		Config:  cfg,
		PDTools: manager,
		Recon:   service,
	}))
	item := requireSelfCheckItem(t, report, selfcheck.ItemServiceRecon)
	assert.Equal(t, health.StateReady, item.Tools["subfinder"].State)
	assert.Equal(t, health.StateReady, item.Tools["dnsx"].State)
	assert.Contains(t, item.Detail, "subfinder")
	assert.Contains(t, item.Detail, "dnsx")
}

func TestSelfCheckDoesNotReportMissingDNSBinariesAsReady(t *testing.T) {
	cfg := &config.Config{}
	cfg.Recon.Enabled = true
	cfg.Recon.DNSEnabled = true
	cfg.PDTools.Subfinder.Enabled = true
	cfg.PDTools.Subfinder.BinaryPath = "Z:\\missing\\subfinder.exe"
	cfg.PDTools.Dnsx.Enabled = true
	cfg.PDTools.Dnsx.BinaryPath = "Z:\\missing\\dnsx.exe"

	manager := BuildPDToolsManager(cfg)
	service := BuildReconService(cfg, nil, nil, nil, manager)
	require.NotNil(t, service)

	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{
		Config:  cfg,
		PDTools: manager,
		Recon:   service,
	}))
	reconItem := requireSelfCheckItem(t, report, selfcheck.ItemServiceRecon)
	assert.Equal(t, health.StateDisabled, reconItem.Tools["subfinder"].State)
	assert.Equal(t, health.StateDisabled, reconItem.Tools["dnsx"].State)
	assert.Contains(t, reconItem.Detail, "DNS")

	pdtoolsItem := requireSelfCheckItem(t, report, selfcheck.ItemServicePDTools)
	assert.Equal(t, health.StateMissingDependency, pdtoolsItem.State)
	assert.Equal(t, health.StateMissingDependency, pdtoolsItem.Tools["subfinder"].State)
	assert.Equal(t, health.StateMissingDependency, pdtoolsItem.Tools["dnsx"].State)
	assert.Contains(t, pdtoolsItem.Tools["subfinder"].Detail, "subfinder.exe")
	assert.Contains(t, pdtoolsItem.Tools["dnsx"].Detail, "dnsx.exe")
}

func requireSelfCheckItem(t *testing.T, report selfcheck.Report, name string) selfcheck.Item {
	t.Helper()
	for _, item := range report.Items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("report has no item %q", name)
	return selfcheck.Item{}
}
