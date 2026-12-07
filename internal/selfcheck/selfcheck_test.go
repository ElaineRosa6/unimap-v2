package selfcheck_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/hostinfo"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var checkTime = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)

// healthySnapshot 是"配置齐全、本地都就绪"的基准快照：每个用例只改它关心的那一处，
// 这样"哪一条结论变了"一眼可见。
func healthySnapshot() selfcheck.Snapshot {
	return selfcheck.Snapshot{
		Now:        checkTime,
		Host:       hostinfo.Info{Session: true, ClientName: "test-host", ClientVersion: "1.2.3", ProtocolVersion: "2025-06-18", Roots: true},
		ConfigPath: "configs/config.yaml",
		Integrations: []selfcheck.Integration{
			{Name: "fofa", Enabled: true, CredentialSlots: 1, Registered: true, Authenticated: true},
		},
		Credentials: []selfcheck.Credential{
			{Integration: "fofa", ID: "fofa#legacy", Usable: true},
		},
		Skills:  []string{"query_assets", "self_check"},
		Browser: selfcheck.Browser{Enabled: true, Available: true, ChromePath: "C:/chrome.exe", ProfileDir: "C:/profile"},
		PDTools: health.Component{State: health.StateDisabled, Detail: "no PD tool is enabled in the pdtools configuration"},
		Endpoints: []selfcheck.Endpoint{
			{Integration: "fofa", URL: "https://fofa.info", Valid: true, Note: "地址语法在本地检查通过"},
		},
	}
}

// emptyConfigSnapshot 是"空配置"：没有启用任何集成，也没有凭据。
func emptyConfigSnapshot() selfcheck.Snapshot {
	snapshot := healthySnapshot()
	snapshot.Integrations = []selfcheck.Integration{
		{Name: "fofa", Enabled: false},
		{Name: "hunter", Enabled: false},
	}
	snapshot.Credentials = nil
	snapshot.Endpoints = []selfcheck.Endpoint{
		{Integration: "fofa", Note: "留空：使用适配器内置的默认地址", Valid: true},
	}
	return snapshot
}

func TestFullyConfiguredSnapshotHasNoMissingItems(t *testing.T) {
	report := selfcheck.Collect(healthySnapshot())

	assert.True(t, report.Ready)
	assert.Empty(t, report.NotReady)
	assert.Equal(t, checkTime, report.CheckedAt)
	require.NotEmpty(t, report.Summary)
	assert.Contains(t, report.Summary[0], "fofa", "summary 的第一条必须说清现在能发出请求的集成")

	// 配置齐全但没有发过真实请求：引擎与凭据都只能是 unverified，不许写成 ready。
	assert.Equal(t, health.StateUnverified, requireItem(t, report, selfcheck.ItemServiceEngines).State)
	assert.Equal(t, health.StateUnverified, requireItem(t, report, selfcheck.ItemServiceCredentials).State)
	assert.Equal(t, health.StateUnverified, requireItem(t, report, selfcheck.ItemUpstreamEndpoints).State)
}

func TestEmptyConfigIsNotReadyAndSaysWhatToConfigure(t *testing.T) {
	report := selfcheck.Collect(emptyConfigSnapshot())

	assert.False(t, report.Ready)
	assert.Contains(t, report.NotReady, selfcheck.ItemServiceEngines)
	assert.Contains(t, report.NotReady, selfcheck.ItemServiceCredentials)

	engines := requireItem(t, report, selfcheck.ItemServiceEngines)
	assert.Equal(t, health.StateMissingDependency, engines.State)
	assert.Contains(t, engines.Detail, "没有任何集成能发出请求")
	assert.Contains(t, engines.Fix, "configs/config.yaml")

	credentials := requireItem(t, report, selfcheck.ItemServiceCredentials)
	assert.Contains(t, credentials.Detail, "一把凭据都没有")
	assert.NotEmpty(t, credentials.Fix)

	assert.Equal(t, health.StateDisabled, engines.Tools["fofa"].State, "没启用的集成是 disabled，不是缺项")
}

func TestCredentialsWithoutAnEnabledEnginePointAtTheSwitch(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Integrations = []selfcheck.Integration{{Name: "fofa", Enabled: false, CredentialSlots: 2}}
	// 没接进注册表就没有池子，因此没有运行时槽位状态——这正是"只有凭据没有引擎"。
	snapshot.Credentials = nil

	report := selfcheck.Collect(snapshot)
	engines := requireItem(t, report, selfcheck.ItemServiceEngines)

	tool := engines.Tools["fofa"]
	assert.Equal(t, health.StateMissingDependency, tool.State)
	assert.Contains(t, tool.Detail, "fofa.enabled 是 false")
	assert.Contains(t, tool.Detail, "2 把凭据")
	assert.Contains(t, engines.Fix, "enabled")

	credentials := requireItem(t, report, selfcheck.ItemServiceCredentials)
	assert.Contains(t, credentials.Detail, "2 把凭据属于当前不参与查询的集成")
	assert.False(t, report.Ready)
}

func TestEnabledEngineWithoutCredentialsIsMissingDependency(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Integrations = []selfcheck.Integration{
		{Name: "fofa", Enabled: true, CredentialSlots: 1, Registered: true, Authenticated: true},
		{Name: "hunter", Enabled: true, Registered: true, Authenticated: false},
	}

	report := selfcheck.Collect(snapshot)
	engines := requireItem(t, report, selfcheck.ItemServiceEngines)

	assert.Equal(t, health.StateMissingDependency, engines.State)
	assert.Contains(t, engines.Tools["hunter"].Detail, "hunter.enabled 是 true，但没有可用凭据")
	assert.Contains(t, engines.Tools["fofa"].Detail, "已注册")
	assert.NotEmpty(t, engines.Fix)
	assert.False(t, report.Ready)
}

func TestEnabledButUnwiredIntegrationIsReportedAsAWiringGap(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Integrations = []selfcheck.Integration{
		{Name: "fofa", Enabled: true, CredentialSlots: 1, Registered: true, Authenticated: true},
		{Name: "censys", Enabled: true, CredentialSlots: 1, Registered: false},
	}

	report := selfcheck.Collect(snapshot)
	engines := requireItem(t, report, selfcheck.ItemServiceEngines)

	assert.Contains(t, engines.Tools["censys"].Detail, "没有把它接进任何可调用的通道")
	assert.Equal(t, health.StateMissingDependency, engines.State, "配好却没接上不能算就绪")
}

func TestReconReportsSubfinderAndDNSXIndependently(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Recon = selfcheck.Recon{
		Enabled:   true,
		Subfinder: true,
		DNSX:      true,
	}

	report := selfcheck.Collect(snapshot)
	recon := requireItem(t, report, selfcheck.ItemServiceRecon)

	assert.Equal(t, health.StateUnverified, recon.State)
	assert.Contains(t, recon.Detail, "subfinder")
	assert.Contains(t, recon.Detail, "dnsx")
	assert.Equal(t, health.StateReady, recon.Tools["subfinder"].State)
	assert.Equal(t, health.StateReady, recon.Tools["dnsx"].State)
}

func TestReconWithoutAnyChannelIsMissingAndClosedToolsStayDisabled(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Recon = selfcheck.Recon{Enabled: true}

	report := selfcheck.Collect(snapshot)
	recon := requireItem(t, report, selfcheck.ItemServiceRecon)

	assert.Equal(t, health.StateMissingDependency, recon.State)
	assert.Contains(t, recon.Detail, "没有接上任何种子扩充通道")
	assert.Contains(t, recon.Fix, "pdtools.subfinder")
	assert.Contains(t, recon.Fix, "pdtools.dnsx")
	assert.Equal(t, health.StateDisabled, recon.Tools["subfinder"].State)
	assert.Equal(t, health.StateDisabled, recon.Tools["dnsx"].State)
	assert.NotEqual(t, health.StateReady, recon.Tools["subfinder"].State)
	assert.NotEqual(t, health.StateReady, recon.Tools["dnsx"].State)
}

func TestMissingBrowserProfileAndMissingChromePointAtDifferentKeys(t *testing.T) {
	profileCase := healthySnapshot()
	profileCase.Browser = selfcheck.Browser{
		Enabled:    true,
		ChromePath: "C:/chrome.exe",
		Reason:     `browser.profile_dir "C:/nope" 不可用：先用它启动一次浏览器并登录目标站点，再抓取`,
	}
	profileReport := selfcheck.Collect(profileCase)
	profileItem := requireItem(t, profileReport, selfcheck.ItemServiceBrowser)
	assert.Equal(t, health.StateMissingDependency, profileItem.State)
	assert.Contains(t, profileItem.Fix, "profile_dir")
	assert.Contains(t, profileItem.Detail, "profile_dir")
	assert.False(t, profileReport.Ready)

	chromeCase := healthySnapshot()
	chromeCase.Browser = selfcheck.Browser{Enabled: true, Reason: "没有找到可用浏览器：在配置里写明 browser.chrome_path"}
	chromeItem := requireItem(t, selfcheck.Collect(chromeCase), selfcheck.ItemServiceBrowser)
	assert.Equal(t, health.StateMissingDependency, chromeItem.State)
	assert.Contains(t, chromeItem.Fix, "chrome_path")
}

func TestDisabledBrowserIsNotAMissingItemButStillSaysHowToEnableIt(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Browser = selfcheck.Browser{Enabled: false, Reason: "browser capture is disabled: set browser.enabled=true"}

	report := selfcheck.Collect(snapshot)
	browser := requireItem(t, report, selfcheck.ItemServiceBrowser)
	assert.Equal(t, health.StateDisabled, browser.State)
	assert.Contains(t, browser.Fix, "browser.enabled")
	assert.True(t, report.Ready, "明确关闭的能力不是缺项")
}

func TestAllCredentialsCoolingIsAMissingItemWithTheRecoveryTime(t *testing.T) {
	reset := checkTime.Add(30 * time.Minute)
	snapshot := healthySnapshot()
	snapshot.Credentials = []selfcheck.Credential{
		{Integration: "fofa", ID: "fofa#1", Kind: engine.FailureRateLimited, Reason: "429 Too Many Requests", RetryAfter: reset},
		{Integration: "fofa", ID: "fofa#2", Kind: engine.FailureQuotaExhausted, Reason: "balance exhausted", RetryAfter: reset.Add(10 * time.Minute)},
	}

	report := selfcheck.Collect(snapshot)
	credentials := requireItem(t, report, selfcheck.ItemServiceCredentials)

	assert.Equal(t, health.StateMissingDependency, credentials.State)
	assert.Contains(t, credentials.Detail, "全都不可用")
	assert.Contains(t, credentials.Detail, reset.Format(time.RFC3339), "必须给出最早恢复时间")
	assert.NotEmpty(t, credentials.Fix)
	assert.Equal(t, health.StateMissingDependency, credentials.Tools["fofa#1"].State)
	assert.Contains(t, credentials.Tools["fofa#1"].Detail, "rate_limited")
	assert.Contains(t, credentials.Tools["fofa#2"].Detail, "quota_exhausted")
	assert.False(t, report.Ready)
}

func TestPartiallyCoolingCredentialsArePartialNotMissing(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Credentials = []selfcheck.Credential{
		{Integration: "fofa", ID: "fofa#1", Usable: true},
		{Integration: "fofa", ID: "fofa#2", Kind: engine.FailureRateLimited, Reason: "429", RetryAfter: checkTime.Add(time.Minute)},
	}

	report := selfcheck.Collect(snapshot)
	credentials := requireItem(t, report, selfcheck.ItemServiceCredentials)

	assert.Equal(t, health.StatePartial, credentials.State)
	assert.Contains(t, credentials.Detail, "1/2 把凭据可用")
	assert.NotEmpty(t, credentials.Fix)
	assert.True(t, report.Ready, "还有可用凭据就不是缺项")
}

func TestInvalidEndpointIsAnErrorWithAnAddressFix(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Endpoints = []selfcheck.Endpoint{
		{Integration: "fofa", URL: "fofa.info", Note: "不是 http/https 地址（需要带主机名与 http(s) 协议头）"},
	}

	report := selfcheck.Collect(snapshot)
	endpoints := requireItem(t, report, selfcheck.ItemUpstreamEndpoints)

	assert.Equal(t, health.StateError, endpoints.State)
	assert.Equal(t, health.StateError, endpoints.Tools["fofa"].State)
	assert.NotEmpty(t, endpoints.Fix)
	assert.False(t, report.Ready)
}

// 缺项必须带"怎么补"；service / upstream 两层里就绪与未验证的条目不塞补救动作。
// 宿主层不在此列：那几条是服务端替宿主递话的排查动作，本来就不是缺项。
func TestEveryMissingItemCarriesAFixAndProvenItemsDoNot(t *testing.T) {
	snapshots := map[string]selfcheck.Snapshot{
		"healthy":      healthySnapshot(),
		"empty config": emptyConfigSnapshot(),
		"credentials only": func() selfcheck.Snapshot {
			snapshot := healthySnapshot()
			snapshot.Integrations = []selfcheck.Integration{{Name: "fofa", Enabled: false, CredentialSlots: 1}}
			return snapshot
		}(),
	}

	for name, snapshot := range snapshots {
		t.Run(name, func(t *testing.T) {
			report := selfcheck.Collect(snapshot)
			require.NotEmpty(t, report.Items)
			for _, item := range report.Items {
				switch item.State {
				case health.StateMissingDependency, health.StateError:
					assert.NotEmptyf(t, item.Fix, "缺项 %s 必须说明怎么补", item.Name)
				case health.StateReady, health.StateUnverified:
					if item.Layer == selfcheck.LayerHost {
						continue
					}
					assert.Emptyf(t, item.Fix, "没有要补的条目 %s 不该带 fix", item.Name)
				}
			}
		})
	}
}

func TestHostLayerIsUnverifiedOutsideAnMCPSession(t *testing.T) {
	snapshot := healthySnapshot()
	snapshot.Host = hostinfo.Info{}

	report := selfcheck.Collect(snapshot)
	for _, name := range []string{selfcheck.ItemHostSession, selfcheck.ItemHostToolVisibility} {
		item := requireItem(t, report, name)
		assert.Equal(t, health.StateUnverified, item.State)
		assert.Contains(t, item.Detail, "MCP 会话")
	}
	assert.True(t, report.Ready, "CLI 里看不到宿主不是缺项")
}

func TestHostLayerReportsClientIdentityWhenTheSessionProvidesIt(t *testing.T) {
	report := selfcheck.Collect(healthySnapshot())

	session := requireItem(t, report, selfcheck.ItemHostSession)
	assert.Equal(t, health.StateReady, session.State)
	assert.Contains(t, session.Detail, "test-host 1.2.3")
	assert.Contains(t, session.Detail, "roots")

	visibility := requireItem(t, report, selfcheck.ItemHostToolVisibility)
	assert.Equal(t, health.StateReady, visibility.State)
	assert.Contains(t, visibility.Detail, "self_check 现在正被调用")
}

// 两个实测坑的补救动作必须各自出现且不同：它们从外面看一模一样，混淆了就会
// 让人去改错的地方。
func TestTheTwoHostPitfallsHaveDistinctRemedies(t *testing.T) {
	report := selfcheck.Collect(healthySnapshot())

	visibility := requireItem(t, report, selfcheck.ItemHostToolVisibility)
	approval := requireItem(t, report, selfcheck.ItemHostToolApproval)
	require.NotEmpty(t, visibility.Fix)
	require.NotEmpty(t, approval.Fix)
	assert.Contains(t, visibility.Fix, "mcp_optional_startup_grace_ms")
	assert.Contains(t, approval.Fix, "default_tools_approval_mode")
	assert.NotEqual(t, visibility.Fix, approval.Fix)
	assert.Equal(t, health.StateUnverified, approval.State, "审批拦截服务端观察不到，只能标 unverified")
}

// 同一份 Report 既渲染成给人看的清单，也序列化成 MCP 的结构化返回值：两边必须
// 来自同一次判定，字段不能只在 Go 结构里存在。
func TestOneReportRendersAsTextAndAsStructuredJSON(t *testing.T) {
	report := selfcheck.Collect(emptyConfigSnapshot())

	text := selfcheck.RenderText(report)
	assert.Contains(t, text, "我现在能做什么")
	assert.Contains(t, text, selfcheck.ItemServiceEngines)
	assert.Contains(t, text, "怎么补：")
	assert.Contains(t, text, "退出码 1")

	encoded, err := json.Marshal(report)
	require.NoError(t, err)
	var decoded struct {
		CheckedAt time.Time        `json:"checked_at"`
		Ready     bool             `json:"ready"`
		Summary   []string         `json:"summary"`
		Items     []map[string]any `json:"items"`
		NotReady  []string         `json:"not_ready"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))

	assert.False(t, decoded.Ready)
	assert.Equal(t, checkTime, decoded.CheckedAt)
	assert.NotEmpty(t, decoded.Summary)
	assert.Equal(t, report.NotReady, decoded.NotReady)
	require.Len(t, decoded.Items, len(report.Items))

	for _, item := range decoded.Items {
		assert.NotEmpty(t, item["name"])
		// 嵌入的 health.Component 必须被拍平到顶层，而不是塞在子对象里。
		assert.NotEmpty(t, item["state"], "item %v must publish state at the top level", item["name"])
	}
	tools, ok := itemJSON(t, decoded.Items, selfcheck.ItemServiceEngines)["tools"].(map[string]any)
	require.True(t, ok, "engines 条目必须带逐集成的细分项")
	assert.Contains(t, tools, "fofa")
}

func requireItem(t *testing.T, report selfcheck.Report, name string) selfcheck.Item {
	t.Helper()
	for _, item := range report.Items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("report has no item %q (items: %v)", name, itemNames(report))
	return selfcheck.Item{}
}

func itemNames(report selfcheck.Report) []string {
	names := make([]string, 0, len(report.Items))
	for _, item := range report.Items {
		names = append(names, item.Name)
	}
	return names
}

func itemJSON(t *testing.T, items []map[string]any, name string) map[string]any {
	t.Helper()
	for _, item := range items {
		if item["name"] == name {
			return item
		}
	}
	t.Fatalf("encoded report has no item %q", name)
	return nil
}
