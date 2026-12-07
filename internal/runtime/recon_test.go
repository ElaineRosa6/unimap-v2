package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// offlineICPEnumerator 是只有"已启用"这一个事实的 ICP 通道：它不碰网络，用来
// 验证"有通道就注册工具"这条判定，而不是验证备案查询本身。
type offlineICPEnumerator struct{}

func (offlineICPEnumerator) IsEnabled() bool { return true }

func (offlineICPEnumerator) Search(context.Context, string, []string, int, int) (*icp.SearchResult, error) {
	return &icp.SearchResult{}, nil
}

func TestBuildReconServiceStaysNilWhileTheSwitchIsOff(t *testing.T) {
	assert.Nil(t, BuildReconService(nil, nil, nil, nil, nil), "没有配置对象就不装配")

	cfg := &config.Config{}
	assert.Nil(t, BuildReconService(cfg, nil, nil, nil, nil), "recon.enabled 是 false 时不装配")

	cfg.Recon.Enabled = true
	reconSvc := BuildReconService(cfg, nil, nil, nil, nil)
	require.NotNil(t, reconSvc, "配置打开了就装配：通道缺哪条由各阶段如实报 skipped")
	assert.False(t, reconSvc.Enabled(), "一条通道都没有时它不算可用，技能注册点据此跳过")
}

// ConfiguredReconLimits 不替配置补默认值：recon.DefaultLimits() 是唯一来源，
// 两边各写一套数字迟早会漂。
func TestConfiguredReconLimitsLeavesZeroValuesToTheReconPackage(t *testing.T) {
	assert.Equal(t, recon.Limits{}, ConfiguredReconLimits(nil))
	assert.Equal(t, recon.Limits{}, ConfiguredReconLimits(&config.Config{}),
		"零值配置必须原样传下去，默认值由 recon.DefaultLimits() 补")

	cfg := &config.Config{}
	cfg.Recon.MaxSubjects = 3
	cfg.Recon.MaxAssets = 50
	cfg.Recon.DeadlineSeconds = 30

	limits := ConfiguredReconLimits(cfg)
	assert.Equal(t, 3, limits.MaxSubjects)
	assert.Equal(t, 50, limits.MaxAssets)
	assert.Equal(t, 30*time.Second, limits.Deadline)
}

// 备案号探测的两个上限与引擎页宽也必须从配置走到 Limits：这三个字段以前没有读取方，
// 写在配置里不生效。
func TestConfiguredReconLimitsCarriesLicenceProbesAndEnginePageSize(t *testing.T) {
	cfg := &config.Config{}
	cfg.Recon.ICPLicenceVariants = 2
	cfg.Recon.ICPLicenceProbes = 6
	cfg.Recon.EnginePageSize = 50

	limits := ConfiguredReconLimits(cfg)
	assert.Equal(t, 2, limits.ICPLicenceVariants)
	assert.Equal(t, 6, limits.ICPLicenceProbes)
	assert.Equal(t, 50, limits.EnginePageSize)

	// 走一遍 recon 自己的归一：配了的值要活下来，没配的由默认值补。
	normalized := limits.Narrow(recon.Request{})
	assert.Equal(t, 2, normalized.ICPLicenceVariants)
	assert.Equal(t, 6, normalized.ICPLicenceProbes)
	assert.Equal(t, 50, normalized.EnginePageSize)
}

func TestConfiguredReconEnginesListsOnlyEnabledEnginesWithADomainTemplate(t *testing.T) {
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Hunter.Enabled = false
	cfg.Censys.Enabled = true
	cfg.DayDayMap.Enabled = true

	assert.Equal(t, []string{"fofa", "censys", "daydaymap"}, ConfiguredReconEngines(cfg),
		"顺序固定：fofa → hunter → quake → zoomeye → shodan → censys → daydaymap")
	assert.Empty(t, ConfiguredReconEngines(nil))
}

func TestBuildReconServiceReportsItsChannelsAndExternalSources(t *testing.T) {
	cfg := &config.Config{}
	cfg.Recon.Enabled = true
	cfg.Recon.DNSEnabled = true
	cfg.ICP.Enabled = true
	cfg.ICP.BaseURL = "https://icp.example.test"
	cfg.Engines.Fofa.Enabled = true

	registry := BuildEngineRegistry(cfg)
	reconSvc := BuildReconService(cfg, BuildICPClient(cfg), BuildFengniaoClient(cfg), service.NewV2QueryService(registry), BuildPDToolsManager(cfg))
	require.NotNil(t, reconSvc)
	assert.True(t, reconSvc.Enabled())

	capabilities := reconSvc.Capabilities()
	assert.True(t, capabilities.ICP)
	assert.True(t, capabilities.DNS)
	assert.Equal(t, []string{"fofa"}, capabilities.EngineNames)
	assert.Equal(t, 1, capabilities.Engines)
	require.Len(t, capabilities.External, 1)
	assert.Equal(t, "crt.sh", capabilities.External[0].Name)
	assert.False(t, capabilities.External[0].Enabled, "crt.sh 默认关闭：配置打开前不该被调用")
	assert.False(t, capabilities.Company, "风鸟没配好时企业数据通道不算可用")

	// 企业数据通道要两个开关同时打开：recon.equity_enabled 决定这次运行用不用它，
	// fengniao 自己的 enabled/凭据决定这条通道存不存在。
	cfg.Fengniao.Enabled = true
	cfg.Fengniao.BaseURL = "https://fengniao.example.test"
	cfg.Fengniao.APIKey = "test-key"
	cfg.Recon.EquityEnabled = true
	reconSvc = BuildReconService(cfg, BuildICPClient(cfg), BuildFengniaoClient(cfg), service.NewV2QueryService(registry), BuildPDToolsManager(cfg))
	assert.True(t, reconSvc.Capabilities().Company)

	// 配置打开只到"允许"，单次运行还要调用方再显式选择一次；自检必须把这两种
	// 状态分开报，而不是笼统写成"已启用"。
	cfg.Recon.ExternalSources.CrtSh.Enabled = true
	reconSvc = BuildReconService(cfg, BuildICPClient(cfg), BuildFengniaoClient(cfg), service.NewV2QueryService(registry), BuildPDToolsManager(cfg))
	require.True(t, reconSvc.Capabilities().External[0].Enabled)
}

func TestBuildReconServiceWithoutAnEngineChannelSkipsTheEngineStage(t *testing.T) {
	cfg := &config.Config{}
	cfg.Recon.Enabled = true
	cfg.Engines.Fofa.Enabled = true

	// 查询门面传 nil：EngineSearcher 是接口，塞一个必然 panic 的实现比 nil 更难
	// 排查。这台部署因此只有"没有引擎通道"这一条结论。
	reconSvc := BuildReconService(cfg, nil, nil, nil, nil)
	require.NotNil(t, reconSvc)
	assert.False(t, reconSvc.Enabled())

	result, err := reconSvc.Run(context.Background(), recon.Request{RootDomains: []string{"qq.com"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"qq.com"}, result.RootDomains)
	assert.False(t, result.Truncated)
}

func TestSelfCheckReportsTheEntityExpansionWorkflow(t *testing.T) {
	cfg := &config.Config{}
	cfg.Recon.Enabled = true
	cfg.Recon.DNSEnabled = true
	cfg.ICP.Enabled = true
	cfg.ICP.BaseURL = "https://icp.example.test"
	cfg.Engines.Fofa.Enabled = true

	registry := BuildEngineRegistry(cfg)
	reconService := BuildReconService(cfg, BuildICPClient(cfg), BuildFengniaoClient(cfg), service.NewV2QueryService(registry), BuildPDToolsManager(cfg))
	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{
		ConfigPath: "configs/config.yaml",
		Config:     cfg,
		Registry:   registry,
		Recon:      reconService,
	}))

	item := requireSelfCheckItem(t, report, selfcheck.ItemServiceRecon)
	assert.Equal(t, health.StateUnverified, item.State,
		"通道齐全但没跑过真实请求：只能是未验证，不是就绪")
	assert.Contains(t, item.Detail, "空间引擎 1 台")
	assert.Equal(t, health.StateReady, item.Tools["icp"].State)
	assert.Equal(t, health.StateReady, item.Tools["dns"].State)
	assert.Contains(t, item.Tools["engines"].Detail, "fofa")
	assert.Equal(t, health.StateDisabled, item.Tools["external:crt.sh"].State)
	assert.Contains(t, item.Tools["external:crt.sh"].Detail, "配置里关着")
}

func TestSelfCheckReportsAMissingChannelAsSomethingToFix(t *testing.T) {
	cfg := &config.Config{}
	cfg.Recon.Enabled = true

	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{
		Config: cfg,
		Recon:  BuildReconService(cfg, nil, nil, nil, nil),
	}))

	item := requireSelfCheckItem(t, report, selfcheck.ItemServiceRecon)
	assert.Equal(t, health.StateMissingDependency, item.State, "开了工作流却没有任何通道是缺项")
	assert.Contains(t, item.Fix, "recon.dns_enabled")
	assert.Contains(t, report.NotReady, selfcheck.ItemServiceRecon)
}

func TestSelfCheckReportsTheWorkflowAsOffWhenItIsNotAssembled(t *testing.T) {
	report := selfcheck.Collect(BuildSelfCheckSnapshot(context.Background(), SelfCheckInputs{Config: &config.Config{}}))

	item := requireSelfCheckItem(t, report, selfcheck.ItemServiceRecon)
	assert.Equal(t, health.StateDisabled, item.State)
	assert.NotEmpty(t, item.Fix)
}

func TestBuildSkillRegistryRegistersExpandEntityOnlyWhenAChannelExists(t *testing.T) {
	registry := BuildEngineRegistry(&config.Config{})
	queryService := service.NewV2QueryService(registry)

	withoutRecon := BuildSkillRegistry(queryService, registry, nil, nil, nil, nil, nil, nil, nil, nil)
	_, err := withoutRecon.Get("expand_entity")
	assert.Error(t, err, "没有实体扩展服务就不该注册一个必然报错的工具")

	// 只有一条离线通道的服务：种子是调用方直接给的根域名，所以整次运行不碰网络。
	reconService := recon.NewService(recon.Options{ICP: offlineICPEnumerator{}})
	require.True(t, reconService.Enabled())

	withRecon := BuildSkillRegistry(queryService, registry, nil, nil, nil, nil, nil, nil, reconService, nil)
	expand, err := withRecon.Get("expand_entity")
	require.NoError(t, err)

	result, err := expand.Execute(context.Background(), map[string]interface{}{"root_domains": []interface{}{"qq.com"}})
	require.NoError(t, err)
	run, ok := result.(*recon.RunResult)
	require.True(t, ok, "技能返回的必须是同一份 RunResult，而不是另造的形状")
	assert.Equal(t, []string{"qq.com"}, run.RootDomains)
	assert.Empty(t, run.Assets)
	require.Len(t, run.Stages, len(reconStageNames()))
	assert.Equal(t, recon.StageSkipped, stageByName(t, run, recon.StageEngines).Status,
		"没有引擎通道的阶段如实标 skipped，而不是静默省略")
	dns := stageByName(t, run, recon.StageDNS)
	assert.Equal(t, recon.StageSkipped, dns.Status)
	assert.Contains(t, dns.Summary, "resolver", "跳过的原因要写在阶段摘要里，而不是让调用方猜")
}

func reconStageNames() []recon.StageName {
	return []recon.StageName{recon.StageInput, recon.StageEquity, recon.StageICP, recon.StageDNS, recon.StageEngines, recon.StageExternal, recon.StageCorrelate}
}

func stageByName(t *testing.T, run *recon.RunResult, name recon.StageName) recon.Stage {
	t.Helper()
	for _, stage := range run.Stages {
		if stage.Name == name {
			return stage
		}
	}
	t.Fatalf("run has no stage %q", name)
	return recon.Stage{}
}

// TestCorrelationFingerprintsReadsEveryEnginesKeyNames 把七台引擎实际写进
// asset.Extra 的键名钉住。correlationFingerprints 按键名关键词归类（icon /
// favicon 归图标，cert / fingerprint 归证书），所以引擎那边键名一改，这里就会
// 静默失配——而失配的表现是 same_certificate / same_icon_hash 永远不触发，
// 不报错、不空结果，只是关联凭空消失。
//
// 键名来源：2026-10-13 第一轮施工后逐台实测的 Extra（Hunter / Quake /
// ZoomEye / Shodan / Censys / DayDayMap 各有回归测试守着），FOFA 的
// icon_hash / cert 要等第二轮的权限阶梯落地后才会有。
func TestCorrelationFingerprintsReadsEveryEnginesKeyNames(t *testing.T) {
	cases := []struct {
		name     string
		extra    map[string]interface{}
		wantIcon string
		wantCert string
	}{
		{
			name:     "hunter：cert 与 icon_hash 都是顶层标量",
			extra:    map[string]interface{}{"cert": "h-cert", "icon_hash": "h-icon", "country": "CN"},
			wantIcon: "h-icon", wantCert: "h-cert",
		},
		{
			name:     "quake：favicon_hash 与 cert",
			extra:    map[string]interface{}{"favicon_hash": "-1234", "cert": "q-cert"},
			wantIcon: "-1234", wantCert: "q-cert",
		},
		{
			name:     "zoomeye：iconhash 顶层，cert 从 ssl.cert.fingerprint 提升",
			extra:    map[string]interface{}{"iconhash": "z-icon", "cert": "z-cert"},
			wantIcon: "z-icon", wantCert: "z-cert",
		},
		{
			name:     "shodan：favicon 与 cert 都从嵌套层提升",
			extra:    map[string]interface{}{"favicon": "-1234", "cert": "s-cert"},
			wantIcon: "-1234", wantCert: "s-cert",
		},
		{
			name:     "censys：cert 从 tls.certificates.leaf 提升",
			extra:    map[string]interface{}{"cert": "c-cert", "censys_service": map[string]interface{}{}},
			wantIcon: "", wantCert: "c-cert",
		},
		{
			name:     "daydaymap：icon_md5 与 cert",
			extra:    map[string]interface{}{"icon_md5": "d-icon", "cert": "d-cert"},
			wantIcon: "d-icon", wantCert: "d-cert",
		},
		{
			name:     "fofa：权限阶梯落地前只有地理三键",
			extra:    map[string]interface{}{"country": "CN", "region": "BJ", "city": "BJ"},
			wantIcon: "", wantCert: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			icon, cert := correlationFingerprints(tc.extra)
			if icon != tc.wantIcon {
				t.Errorf("icon = %q, want %q", icon, tc.wantIcon)
			}
			if cert != tc.wantCert {
				t.Errorf("cert = %q, want %q", cert, tc.wantCert)
			}
		})
	}
}

// 嵌套值明确不当指纹：拿一段 JSON 去比相等只会把两条无关资产连起来。
func TestCorrelationFingerprintsRejectsNestedValues(t *testing.T) {
	extra := map[string]interface{}{
		"ssl":       map[string]interface{}{"cert": map[string]interface{}{"fingerprint": "x"}},
		"favicon":   map[string]interface{}{"hash": -1234},
		"unknown":   map[string]interface{}{"icon_sha256": "y"},
		"hostnames": []interface{}{"a.com", "b.com"},
	}
	icon, cert := correlationFingerprints(extra)
	if icon != "" || cert != "" {
		t.Errorf("icon = %q, cert = %q, want both empty（嵌套与列表都不是指纹）", icon, cert)
	}
}

func TestReconAssetFromProcessedCarriesBodyBannerAndFingerprints(t *testing.T) {
	processed := &processor.ProcessedAsset{
		UnifiedAsset: &model.UnifiedAsset{
			IP:          "203.0.113.10",
			Port:        443,
			Protocol:    "https",
			Host:        "a.example.com",
			URL:         "https://a.example.com",
			Title:       "A",
			BodySnippet: " HTTP/1.1 200 OK\r\nServer: nginx ",
			Source:      "fofa",
			Extra: map[string]interface{}{
				"body":        " <html>body</html> ",
				"icon_hash":   "icon-1",
				"cert_sha256": "cert-1",
			},
		},
		Sources: []string{"fofa", "hunter"},
	}

	asset, ok := reconAssetFromProcessed(processed)
	require.True(t, ok)
	assert.Equal(t, "<html>body</html>", asset.Body)
	assert.Equal(t, "HTTP/1.1 200 OK\r\nServer: nginx", asset.Banner)
	assert.Equal(t, "fofa", asset.Source)
	assert.Equal(t, []string{"fofa", "hunter"}, asset.Sources)
	assert.Equal(t, "icon-1", asset.Icon)
	assert.Equal(t, "cert-1", asset.Cert)
}

func TestReconAssetFromProcessedOmitsEmptyBodyAndBannerJSON(t *testing.T) {
	asset, ok := reconAssetFromProcessed(&processor.ProcessedAsset{
		UnifiedAsset: &model.UnifiedAsset{IP: "203.0.113.11", Port: 80},
	})
	require.True(t, ok)
	assert.Empty(t, asset.Body)
	assert.Empty(t, asset.Banner)

	raw, err := json.Marshal(asset)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	assert.NotContains(t, fields, "body", "空正文不应在 JSON 中造出 body 字段")
	assert.NotContains(t, fields, "banner", "空 Banner 不应在 JSON 中造出 banner 字段")
}

func TestReconAssetFromProcessedRejectsAnEmptyAsset(t *testing.T) {
	_, ok := reconAssetFromProcessed(nil)
	assert.False(t, ok)

	_, ok = reconAssetFromProcessed(&processor.ProcessedAsset{})
	assert.False(t, ok)
}
