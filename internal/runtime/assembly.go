package runtime

import (
	"fmt"

	"github.com/ElaineRosa6/unimap-v2/internal/browser"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/github"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

// Assembly 是一次完整装配的产物：HTTP 服务端要它来建各条接口，CLI 要它来跑
// `unimap-cli call`（不经 HTTP）。两边共用同一份装配，避免"CLI 能跑、服务端
// 跑不了"这类只有上线才发现的漂移。
type Assembly struct {
	SkillRegistry     *skill.SkillRegistry
	QueryService      *service.V2QueryService
	EngineRegistry    *engine.EngineRegistry
	CredentialManager *credentials.Manager
	ICPClient         *icp.Client
	FengniaoClient    *fengniao.Client
	GitHubClient      *github.Client
	Capturer          *browser.Capturer
	ReachProber       *reachability.Prober
	PDTools           *pdtools.Manager
	ReconService      *recon.Service
}

// Assemble 按配置把进程级部件全部装好，并注册技能表。
//
// 装配顺序是有依赖的：查询服务要先拿到引擎与 PDTools，实体扩展要拿到 ICP 与
// 企业数据通道，自检要拿到"除了技能表以外的一切"。这几点和 web.NewServer 里
// 原来的内联装配完全一致——本函数就是从那里抽出来的，不是另写一份。
func Assemble(cfg *config.Config) (*Assembly, error) {
	if cfg == nil {
		return nil, fmt.Errorf("assemble: nil config")
	}

	engineRegistry := BuildEngineRegistry(cfg)

	queryService := service.NewV2QueryService(engineRegistry)
	ApplySystemOptions(cfg, queryService)
	if cfg.Persistence.Enabled {
		queryService.SetResultStore(service.NewFileResultStore(
			cfg.Persistence.Directory, cfg.Persistence.RetentionDays, cfg.Persistence.MaxRecords))
	}

	icpClient := BuildICPClient(cfg)
	pdTools := BuildPDToolsManager(cfg)
	fengniaoClient := BuildFengniaoClient(cfg)
	// 可达性探测器进程级一份：HTTP 接口与 Skill 共用，两处的算力边界因此一致。
	reachProber := BuildReachabilityProber(cfg)
	githubClient := BuildGitHubClient(cfg)
	queryService.SetPDTools(pdTools)

	proxyURL := ConfiguredProxyURL(cfg)
	if proxyURL != "" {
		pdTools.SetProxy(proxyURL)
	}

	credentialManager, err := credentials.NewManager(
		credentials.NewStore(cfg.Web.Auth.CredentialStore, cfg.Web.Auth.CredentialKeyFile),
		engineRegistry,
		credentials.Config{
			ProxyURL:    proxyURL,
			HTTPOptions: ConfiguredHTTPOptions(cfg),
			// 每台引擎自己的超时与速率上限。凭据池重建成员时按引擎名取这两张表，
			// 否则"配了 timeout/qps"只在第一次装配时生效，换一把 Key 就丢了。
			EngineHTTPOptions: ConfiguredEngineHTTPOptions(cfg),
			EngineQPS:         ConfiguredEngineQPS(cfg),
			// 轮换策略与空间引擎池同一份：system.credential_pool 是全进程一套说法。
			MaxAttempts:   ConfiguredCredPoolMaxAttempts(cfg),
			MemoryOptions: ConfiguredCredPoolMemoryOptions(cfg),
			BaseURLs:      ConfiguredBaseURLs(cfg),
			// 配置文件里的凭据是池子的基础槽位；加密存储里只放运行期改过的
			// 槽位，按 id 覆盖到这些槽位上。
			BaseRecords: ConfiguredCredentialRecords(cfg),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("initialize credential manager: %w", err)
	}

	capturer := BuildBrowserCapturer(cfg)
	reconService := BuildReconService(cfg, icpClient, fengniaoClient, queryService, pdTools)
	selfCheckInputs := &SelfCheckInputs{
		Config:   cfg,
		Registry: engineRegistry,
		ICP:      icpClient,
		Fengniao: fengniaoClient,
		GitHub:   githubClient,
		Capturer: capturer,
		PDTools:  pdTools,
		Recon:    reconService,
	}
	registry := BuildSkillRegistry(queryService, engineRegistry, icpClient, fengniaoClient,
		githubClient, capturer, selfCheckInputs, BuildEvidenceStore(cfg), reconService, reachProber)

	return &Assembly{
		SkillRegistry:     registry,
		QueryService:      queryService,
		EngineRegistry:    engineRegistry,
		CredentialManager: credentialManager,
		ICPClient:         icpClient,
		FengniaoClient:    fengniaoClient,
		GitHubClient:      githubClient,
		Capturer:          capturer,
		ReachProber:       reachProber,
		PDTools:           pdTools,
		ReconService:      reconService,
	}, nil
}

// BuildSkillRegistryFromConfig 是 CLI 用的入口：只要技能表。
func BuildSkillRegistryFromConfig(cfg *config.Config) (*skill.SkillRegistry, error) {
	assembly, err := Assemble(cfg)
	if err != nil {
		return nil, err
	}
	return assembly.SkillRegistry, nil
}
