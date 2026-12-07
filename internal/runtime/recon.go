package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

// BuildReconStore 建运行记录库，落在配置的持久化目录的 recon 子目录下。没有配
// 持久化目录时返回 nil：记录写到哪里必须由配置说了算。
func BuildReconStore(cfg *config.Config) *recon.Store {
	if cfg == nil || strings.TrimSpace(cfg.Persistence.Directory) == "" {
		return nil
	}
	return recon.NewStore(filepath.Join(cfg.Persistence.Directory, "recon"))
}

// ConfiguredReconLimits 把配置里的上限读成 recon.Limits。零值字段不在配置层补：
// recon.DefaultLimits() 是唯一的默认值来源（决议 §6），两处各写一套迟早会漂。
func ConfiguredReconLimits(cfg *config.Config) recon.Limits {
	if cfg == nil {
		return recon.Limits{}
	}
	return recon.Limits{
		MaxSubjects:        cfg.Recon.MaxSubjects,
		ICTPagesPerSubject: cfg.Recon.ICPPagesPerSubject,
		ICPPageSize:        cfg.Recon.ICPPageSize,
		ICPPageSizeMax:     cfg.Recon.ICPPageSizeMax,
		ICPMinIntervalMS:   cfg.Recon.ICPMinIntervalMS,
		ICPSleepCeilingMS:  cfg.Recon.ICPSleepCeilingMS,
		ICPPagesHardMax:    cfg.Recon.ICPPagesHardMax,
		ICPScanRounds:      cfg.Recon.ICPScanRounds,
		ICPScanRoundsMax:   cfg.Recon.ICPScanRoundsMax,
		ICPLicenceVariants: cfg.Recon.ICPLicenceVariants,
		ICPLicenceProbes:   cfg.Recon.ICPLicenceProbes,
		EnginePageSize:     cfg.Recon.EnginePageSize,
		EquityRounds:       cfg.Recon.EquityRounds,
		EquityRoundsMax:    cfg.Recon.EquityRoundsMax,
		MaxEquityCompanies: cfg.Recon.MaxEquityCompanies,
		MaxRootDomains:     cfg.Recon.MaxRootDomains,
		MaxCandidates:      cfg.Recon.MaxCandidates,
		MaxAssets:          cfg.Recon.MaxAssets,
		MaxHTTPRequests:    cfg.Recon.MaxHTTPRequests,
		MaxEngineSearches:  cfg.Recon.MaxEngineSearches,
		MaxDNSLookups:      cfg.Recon.MaxDNSLookups,
		MaxRecursionRounds: cfg.Recon.MaxRecursionRounds,
		Deadline:           time.Duration(cfg.Recon.DeadlineSeconds) * time.Second,
	}
}

// ConfiguredReconEngines 返回本部署里"已经启用而且有域名查询模板"的引擎，顺序与
// recon 的固定顺序一致。它同时是调用方点名引擎时的允许集合：没启用的引擎在本地
// 就被挡下，而不是等适配器报"不存在"。
func ConfiguredReconEngines(cfg *config.Config) []string {
	allowed := make([]string, 0, 7)
	for _, name := range recon.QueryEngines(nil) {
		if EngineEnabled(cfg, name) {
			allowed = append(allowed, name)
		}
	}
	return allowed
}

// BuildReconService 装配实体扩展工作流。ICP、DNS、引擎与企业数据四个通道按配置各自接上：
// 都没有时服务仍然可用（只做输入规范化与关联推断），但工具注册点会据此判断要不要
// 注册——一个只能返回"什么都查不了"的工具没有意义。
//
// 没有凭据的引擎不会被调用：ConfiguredReconEngines 只列配置里启用的引擎，而
// 确认请求里的引擎名与这份名单取交集。
//
// companyClient 是调用方装配好的风鸟客户端（与 company_query 技能、自检用的是同一个
// 实例）：这里只按 recon.equity_enabled 决定要不要接给股权穿透阶段，不重建客户端——
// 重建会多出一份凭据冷却记忆，"哪把 Key 刚被拒绝过"就分成两份了。
func BuildReconService(cfg *config.Config, icpClient *icp.Client, companyClient *fengniao.Client, queryService *service.V2QueryService, pdTools *pdtools.Manager) *recon.Service {
	if cfg == nil || !cfg.Recon.Enabled {
		// 开关关着就返回 nil：技能注册点据此跳过注册，工具列表里不会出现一个
		// 必然报错的假选项。
		return nil
	}
	options := recon.Options{
		Engines:     newReconEngineSearcher(queryService),
		Store:       BuildReconStore(cfg),
		Limits:      ConfiguredReconLimits(cfg),
		EngineNames: ConfiguredReconEngines(cfg),
	}
	if icpClient != nil {
		options.ICP = icpClient
	}
	// 企业数据通道只在配置显式打开时才接给实体扩展：风鸟是按额度计费的，而这条工作流
	// 的立场是"调用方给的外部名单优先于付费来源"。不接的时候股权穿透阶段标 skipped，
	// 品牌简称仍然只是提示。
	if cfg.Recon.EquityEnabled && companyClient != nil {
		options.Company = companyClient
	}
	if cfg.Recon.DNSEnabled {
		options.Resolver = recon.SystemResolver{}
		// 配置打开才接入；接入后仍以 Available 为准，二进制缺失会在运行里
		// 标成不确定，而不是悄悄退化成"只解析根域且一切正常"。
		if cfg.PDTools.Subfinder.Enabled {
			options.Subfinder = recon.PDToolsSubfinder{Manager: pdTools}
		}
		if cfg.PDTools.Dnsx.Enabled {
			options.DNSX = recon.PDToolsDNSX{Manager: pdTools}
		}
	}
	// crt.sh 这类第三方来源总是"装配着但默认关闭"：只有配置打开、调用方又在这次
	// 运行里显式选择，它才会被调用。留在列表里，是为了让自检与证据能如实报出
	// "这个来源存在，当前是关的"。
	options.External = []recon.ExternalSource{
		&recon.CertificateTransparencySource{
			BaseURL:     cfg.Recon.ExternalSources.CrtSh.BaseURL,
			EnabledFlag: cfg.Recon.ExternalSources.CrtSh.Enabled,
			Timeout:     time.Duration(cfg.Recon.ExternalSources.CrtSh.TimeoutSeconds) * time.Second,
			MaxNames:    cfg.Recon.ExternalSources.CrtSh.MaxNames,
		},
	}
	return recon.NewService(options)
}

// newReconEngineSearcher 把共享查询门面收窄成实体扩展要用的那一小块。nil 门面
// 时返回 nil：EngineSearcher 是接口，塞一个"必然 panic 的实现"比 nil 更难排查。
func newReconEngineSearcher(queryService *service.V2QueryService) recon.EngineSearcher {
	if queryService == nil {
		return nil
	}
	return reconEngineSearcher{service: queryService}
}

// reconEngineSearcher 走与 REST/Skill 同一条执行链（模式固定 passive：实体扩展
// 不主动验证端口，也不跑 PDTools），只把返回结果收窄成 recon 需要的那几个字段。
type reconEngineSearcher struct {
	service *service.V2QueryService
}

func (a reconEngineSearcher) Search(ctx context.Context, queries map[string]string, opts recon.EngineSearchOptions) (*recon.EngineQueryResult, error) {
	response, err := a.service.Execute(ctx, service.QueryRequest{
		Queries:   queries,
		PageSize:  opts.PageSize,
		Page:      opts.Page,
		MaxAssets: opts.MaxAssets,
		Mode:      executor.ModePassive,
	})
	if err != nil {
		return nil, err
	}
	result := &recon.EngineQueryResult{
		Assets:  make([]recon.Asset, 0, len(response.ProcessedAssets)),
		Sources: make(map[string]recon.EngineSource, len(response.DetailedEngineStats)),
		Errors:  append([]string(nil), response.Errors...),
		Outcome: string(response.Outcome),
	}
	for name, stats := range response.DetailedEngineStats {
		if stats == nil {
			continue
		}
		source := recon.EngineSource{
			Engine:       name,
			TotalAssets:  stats.TotalAssets,
			Error:        stats.Error,
			ErrorKind:    stats.ErrorKind,
			CredentialID: stats.CredentialID,
			Outcome:      string(response.Outcome),
		}
		if stats.Error != "" {
			source.Outcome = string(executor.OutcomeFailed)
		}
		result.Sources[name] = source
	}
	for _, asset := range response.ProcessedAssets {
		mapped, ok := reconAssetFromProcessed(asset)
		if !ok {
			continue
		}
		result.Assets = append(result.Assets, mapped)
	}
	return result, nil
}

// reconAssetFromProcessed 是引擎资产到实体扩展资产的唯一映射点。正文在通用
// 资产模型里仍走 Extra["body"]，Banner 走 BodySnippet；只有 recon 的顶层
// body / banner 是给调用方直接读取的窄模型字段。
func reconAssetFromProcessed(asset *processor.ProcessedAsset) (recon.Asset, bool) {
	if asset == nil || asset.UnifiedAsset == nil {
		return recon.Asset{}, false
	}
	icon, cert := correlationFingerprints(asset.Extra)
	return recon.Asset{
		IP:       asset.IP,
		Port:     asset.Port,
		Protocol: asset.Protocol,
		Host:     asset.Host,
		URL:      asset.URL,
		Title:    asset.Title,
		Body:     reconBody(asset.Extra),
		Banner:   strings.TrimSpace(asset.BodySnippet),
		Source:   primarySource(asset.Source, asset.Sources),
		Sources:  append([]string(nil), asset.Sources...),
		Icon:     icon,
		Cert:     cert,
	}, true
}

func reconBody(extra map[string]interface{}) string {
	if len(extra) == 0 {
		return ""
	}
	body, _ := extra["body"].(string)
	return strings.TrimSpace(body)
}

// correlationFingerprints 从引擎自己的 extra 里挑出关联推断要用的指纹。字段名
// 各引擎不一样（icon_hash / iconhash / favicon / ssl.cert.fingerprint / cert …），
// 所以按名字里的关键词归类；取不到就是空，推断阶段会跳过这条资产。
func correlationFingerprints(extra map[string]interface{}) (icon string, cert string) {
	for key, value := range extra {
		name := strings.ToLower(key)
		text := fingerprintValue(value)
		if text == "" {
			continue
		}
		if icon == "" && (strings.Contains(name, "icon") || strings.Contains(name, "favicon")) {
			icon = text
			continue
		}
		if cert == "" && (strings.Contains(name, "cert") || strings.Contains(name, "fingerprint")) {
			cert = text
		}
	}
	return icon, cert
}

func fingerprintValue(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case int:
		return fmt.Sprintf("%d", typed)
	case int64:
		return fmt.Sprintf("%d", typed)
	case float64:
		return fmt.Sprintf("%v", typed)
	default:
		// 嵌套结构（有的引擎把整段证书报文放进 extra）不当指纹：拿一段 JSON 去
		// 比相等只会把两条无关资产连起来。
		return ""
	}
}

// primarySource 决定资产的"主要来源"：资产自带 source 就用它，否则用来源列表的
// 第一项。它只填一个可读的标签，完整来源列表仍然原样保留。
func primarySource(source string, sources []string) string {
	if trimmed := strings.TrimSpace(source); trimmed != "" {
		return trimmed
	}
	if len(sources) > 0 {
		return strings.TrimSpace(sources[0])
	}
	return ""
}
