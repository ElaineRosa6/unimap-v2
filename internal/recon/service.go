package recon

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
)

// Package recon 实现实体扩展工作流：从种子主体（完整单位名、根域名，或调用方
// 自己带来的 JSON/CSV 主体名单）出发，按固定阶段扩展出域名与资产，并给每条结论
// 标注来源与时间。
//
// 四条写死的边界（施工单 W7 与决议 §6/§7）：
//
//   - ICP 阶段带节流与退避；上游限流造成的空结果标成"不确定"，不当成"确实没有"。
//   - 每个阶段的产出都带来源（哪个来源、哪条查询、什么时间）；没有来源的结论不写。
//   - 关联推断（同一证书 / 同一图标 / 同一标题）给置信度，并且写明它不是事实，
//     也不能用来扩充主动测试的授权范围。
//   - 外部名单输入优先于付费数据源；crt.sh 这类第三方来源默认可关闭。
//
// 第一版不做断点续跑：每次运行把输入、阶段、证据、预算消耗与不确定项写成一条
// 运行记录（见 Store），那是审计材料，不是"可恢复"声明。

// ICPEnumerator 是备案查询通道。它和 internal/skill 用的是同一份客户端契约，
// 但这里只要这一个方法，不把技能层拖进来。
type ICPEnumerator interface {
	IsEnabled() bool
	Search(ctx context.Context, keyword string, types []string, page, pageSize int) (*icp.SearchResult, error)
}

// CompanyProspector 是企业数据通道（风鸟）收窄成实体扩展要用的那一小块：模糊搜索定
// 主体，再按维度取记录。它和 internal/skill 用的是同一个客户端契约，但这里只要这两个
// 方法，不把技能层拖进来。
type CompanyProspector interface {
	IsEnabled() bool
	Search(ctx context.Context, keyword string) (*fengniao.SearchResult, error)
	Fetch(ctx context.Context, entid string, dimension fengniao.Dimension) (*fengniao.DimensionResult, error)
}

// Request 是一次实体扩展的输入。上限类字段既可以调小也可以上调，但都夹在部署配置值
// 上：配置没写这一项时内置默认值就是天花板，所以单次请求要把某项抬高，前提是部署方
// 先把配置值抬高。三个字段另有独立的部署硬上限，可以在配置值与硬上限之间上调：
// MaxICPPages / ICPRounds（默认只翻 5 页 × 20 条，而上游一个单位名可能报上千条备案）
// 与 EquityRounds。其余字段仍是"这一版保守起步"，只是天花板从"配置值"变成了可调。
type Request struct {
	// Subjects 是外部主体名单（优先入口）：带来源、关系与持股比例原值。
	Subjects []SubjectInput
	// SubjectList 是同一份名单的 JSON/CSV 文本；SubjectListFormat 留空时按内容
	// 自动判断（以 [ 或 { 开头当 JSON，否则当 CSV）。
	SubjectList       string
	SubjectListFormat string
	// UnitNames 与 RootDomains 是"已确认完整单位名 / 根域名"的简写形态。
	UnitNames   []string
	RootDomains []string
	// Keyword 只在调用方手里只有品牌简称时用。ICP 上游是字符精确匹配，"腾讯"这种
	// 简称查不了，所以这个种子进不了 ICP 阶段；装了企业数据通道（风鸟）时，股权穿透
	// 阶段会先拿它做一次模糊搜索，只有落成唯一（或与简称一字不差的）完整企业名才会
	// 变成可查的种子。没装通道、上游说没有匹配、或命中多家时，它仍是 needs_resolution
	// 并写明原因——那不是"没有备案"。
	Keyword string
	// Engines 限定这次用哪些引擎；留空表示全部有域名模板的引擎。
	Engines []string
	// IncludeExternalSources 是"这次运行允许把种子披露给第三方来源"的显式开关。
	// 配置没开、或这里没选，外部来源都不会被调用。
	IncludeExternalSources bool

	MaxSubjects       int
	MaxRootDomains    int
	MaxEngineSearches int
	MaxAssets         int
	MaxHTTPRequests   int
	DeadlineSeconds   int
	// MaxICPPages 与 ICPRounds 可以往上调，最多到部署配置的硬上限
	// （icp_pages_hard_max / icp_scan_rounds_max），并且同样受 HTTP 预算、候选上限与运行
	// 期限约束：翻得更全不等于可以跑得更快。
	MaxICPPages int
	ICPRounds   int
	// MaxICPLicenceVariants 与 MaxICPLicenceProbes 夹在部署配置值上：备案号递归默认每个
	// 基号试 5 个服务序号、单次运行最多探 20 次，要更多由部署方改配置值。
	MaxICPLicenceVariants int
	MaxICPLicenceProbes   int
	// EquityRounds 是股权穿透往两个方向各走几层，可以往上调（最多到部署硬上限）；
	// MaxEquityCompanies 是一次运行最多接纳多少家公司，夹在部署配置值上。
	EquityRounds       int
	MaxEquityCompanies int
	// RecursionRounds 是回灌轮数：把这一轮新发现的根域名当成新种子再查一轮。
	// 夹在部署配置值上（默认 0 即关闭），所以不显式开启的部署行为与从前完全一致。
	RecursionRounds int
}

// RunCaveat 跟着每次运行一起返回：它说明结果的覆盖范围与推断的性质。
const RunCaveat = "Every stage lists its own source (which source, which query, when). Results cover only what the configured sources returned inside this run's budget: a truncated run is a partial picture, not a complete one, and shared-attribute relations are inferences, not facts."

// RunResult 是一次实体扩展的完整产出。
type RunResult struct {
	RunID      string    `json:"run_id"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	// Subjects 是归一化后的种子，含每个种子能不能查、为什么。
	Subjects []Subject `json:"subjects"`
	// Equity 是股权穿透出来的母→子关系，方向固定为母在前；EquityCount 是它的条数。
	Equity      []EquityLink `json:"equity"`
	EquityCount int          `json:"equity_count"`
	// RootDomains 是进入后续扩展的根域名，顺序固定。
	RootDomains []string `json:"root_domains"`
	// Assets 是去重后的资产；AssetCount 是它的条数（放在这里是为了让只看计数的
	// 调用方不必遍历数组）。
	Assets     []Asset `json:"assets"`
	AssetCount int     `json:"asset_count"`
	// DedupeRate = 1 - 去重后条数 / 收到条数。
	DedupeRate float64     `json:"dedupe_rate"`
	Relations  []Relation  `json:"relations"`
	Stages     []Stage     `json:"stages"`
	Budget     BudgetUsage `json:"budget"`
	// Uncertain 汇总所有"没拿到可靠答案"的原因，上游限流造成的空结果一定在里面。
	// 条目是结构化的：kind 让调用方不解析文案就能分类（budget_exhausted /
	// rate_limited / unverified_empty / auth_forbidden / invalid_credential /
	// tool_unavailable / execution_failed / sampling / other），列表类只内联
	// 样本，完整清单见 Detail 里的落盘路径。
	Uncertain []Uncertainty `json:"uncertain,omitempty"`
	// NextSteps 是按这次运行的结局给出的建议动作。它是提示不是授权：调用方
	//（AI）自己判断要不要做、做的话是否在授权范围内。
	NextSteps []string `json:"next_steps,omitempty"`
	// Truncated 为 true 表示这次没跑完：达到任何一项上限或运行期限。
	Truncated bool     `json:"truncated"`
	Notes     []string `json:"notes,omitempty"`
	Caveat    string   `json:"caveat"`
}

// Options 装配一个 Service。除 Limits 外全部可空：缺失的通道在对应阶段标 skipped。
type Options struct {
	ICP     ICPEnumerator
	Engines EngineSearcher
	// Company 是企业数据通道，只被股权穿透阶段用到。没装配、或装配了一个未启用的
	// 客户端（IsEnabled 为 false）时，这个阶段标 skipped。
	Company  CompanyProspector
	Resolver Resolver
	// Subfinder 与 DNSX 是 DNS 阶段的本地工具通道。nil 表示这一版没有装配；
	// 非 nil 时仍要以 Available 为准，配置打开但二进制缺失不能算可用。
	Subfinder SubdomainEnumerator
	DNSX      BatchResolver
	External  []ExternalSource
	Store     *Store
	Limits    Limits
	// EngineNames 是本次部署允许使用的引擎。nil 表示不限制（测试与显式装配）；
	// 非 nil 时请求里的引擎名与它取交集，配置里没启用的引擎不会被真的调用。
	EngineNames []string
	Now         func() time.Time
	// Sleep 是等待实现，测试注入用；nil 时真的等。
	Sleep func(ctx context.Context, d time.Duration) error
}

// Service 是实体扩展的执行者。它只按顺序推进阶段，不做自动递归发现（第一版
// 回灌 0 轮），也不在没有授权的情况下把种子里发现的任何资产拿去主动验证。
type Service struct {
	icp       ICPEnumerator
	engines   EngineSearcher
	company   CompanyProspector
	resolver  Resolver
	subfinder SubdomainEnumerator
	dnsx      BatchResolver
	external  []ExternalSource
	store     *Store
	limits    Limits
	// engineNames 是部署允许的引擎；nil 表示不限制。
	engineNames []string
	now         func() time.Time
	sleep       func(ctx context.Context, d time.Duration) error
}

// NewService 建一个实体扩展服务。
func NewService(opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		icp:         opts.ICP,
		engines:     opts.Engines,
		company:     opts.Company,
		resolver:    opts.Resolver,
		subfinder:   opts.Subfinder,
		dnsx:        opts.DNSX,
		external:    opts.External,
		store:       opts.Store,
		limits:      opts.Limits.WithDefaults(),
		engineNames: opts.EngineNames,
		now:         now,
		sleep:       opts.Sleep,
	}
}

// Enabled 报告这个服务有没有可用的执行通道。没有任何通道时，技能与 CLI 不应
// 注册这个工具——注册一个必然报错的假选项没有意义。
func (s *Service) Enabled() bool {
	if s == nil {
		return false
	}
	return (s.icp != nil && s.icp.IsEnabled()) ||
		s.enginesAvailable() ||
		s.resolver != nil ||
		s.subfinderAvailable() ||
		s.dnsxAvailable() ||
		(s.company != nil && s.company.IsEnabled())
}

// HasActiveScanTools reports whether active subdomain/DNS binaries are attached.
func (s *Service) HasActiveScanTools() bool {
	if s == nil {
		return false
	}
	return s.subfinder != nil || s.dnsx != nil
}

// Limits 返回生效的上限。
func (s *Service) Limits() Limits { return s.limits }

// Store 返回运行记录的落点，可能为 nil（没有持久化目录）。
func (s *Service) Store() *Store { return s.store }

// Capabilities 是本部署里这条工作流的通道装配事实。自检与 CLI 说明用它如实报出
// "哪条通道接着、哪条没有"：它不读网络、也不代表任何通道被真实调用过。
type Capabilities struct {
	// ICP 是 ICP 通道是否可用（配置打开且客户端已装配）。
	ICP bool
	// DNS 是 DNS 解析通道是否接上。
	DNS bool
	// Subfinder 与 DNSX 是 DNS 阶段两个本地工具的可用性（配置开关 + 二进制存在）。
	Subfinder bool
	DNSX      bool
	// Company 是企业数据通道是否接上：接上才可能解析品牌简称、才可能做股权穿透。
	Company bool
	// EngineNames 是本部署允许使用的引擎（按固定顺序）；Engines 是它的数量。
	Engines     int
	EngineNames []string
	// External 是装配着的外部来源，按名字与配置开关报出。默认关闭的来源同样列在
	// 这里，这样"它存在、当前是关的"能被看见。
	External []ExternalCapability
}

// ExternalCapability 是一个外部来源的装配事实。
type ExternalCapability struct {
	Name string
	// Enabled 是配置层开关；打开也只表示"允许在调用方显式选择时使用"。
	Enabled bool
}

// Capabilities 返回当前装配的通道事实。没装配的服务返回零值（各项 false / 0），
// 调用方据此报"没有接上"，而不是替它编一个默认值。
func (s *Service) Capabilities() Capabilities {
	if s == nil {
		return Capabilities{}
	}
	capabilities := Capabilities{
		ICP:       s.icp != nil && s.icp.IsEnabled(),
		DNS:       s.resolver != nil,
		Subfinder: s.subfinderAvailable(),
		DNSX:      s.dnsxAvailable(),
		Company:   s.company != nil && s.company.IsEnabled(),
	}
	if s.engines != nil {
		capabilities.EngineNames = append([]string(nil), s.engineNames...)
		capabilities.Engines = len(capabilities.EngineNames)
	}
	for _, source := range s.external {
		if source == nil {
			continue
		}
		capabilities.External = append(capabilities.External, ExternalCapability{
			Name:    source.Name(),
			Enabled: source.Enabled(),
		})
	}
	return capabilities
}

// Run 执行一次实体扩展。输入错误（名单解析失败）返回 error；上游失败不返回
// error，而是落在对应阶段的证据、uncertain 列表与状态里——一次部分成功的扩展
// 仍然是有用的产出。
func (s *Service) Run(ctx context.Context, req Request) (*RunResult, error) {
	if s == nil {
		return nil, errors.New("recon service is not configured")
	}
	started := s.now()
	limits := s.limits.Narrow(req)
	budget := NewBudget(limits, started)
	recorder := NewRecorder(s.now)
	runCtx, cancel := context.WithTimeout(ctx, limits.Deadline)
	defer cancel()

	inputs, err := SubjectInputsFromRequest(req)
	if err != nil {
		return nil, err
	}

	run := &RunResult{
		RunID:     runID(started),
		StartedAt: started,
		Caveat:    RunCaveat,
		Assets:    []Asset{},
		Equity:    []EquityLink{},
		Relations: []Relation{},
		Subjects:  []Subject{},
		Notes:     []string{},
	}

	subjects, dropped := PrepareSubjects(inputs, req.Keyword, limits.MaxSubjects)
	run.Subjects = subjects
	inputTally := &stageTally{}
	recorder.Open(StageInput, "normalize the seeds and decide which can be queried")
	for _, subject := range subjects {
		recorder.Add(Evidence{
			Stage: StageInput, Kind: KindSubjectInput, Source: subject.Source,
			Query: subject.Key(), Outcome: string(subject.Status), Count: 1,
			Detail: subject.Reason,
		})
		if subject.Status == SubjectReady {
			inputTally.ok++
		} else {
			inputTally.failed++
			recorder.Uncertain(StageInput, UncertainOther, "subject %q was not queried: %s", subject.Key(), subject.Reason)
		}
	}
	if dropped > 0 {
		recorder.Uncertain(StageInput, UncertainBudgetExhausted, "%d seed(s) were dropped by the per-run subject limit of %d: this run does not cover them", dropped, limits.MaxSubjects)
		inputTally.failed++
	}
	recorder.Close(StageInput, inputTally.status(), fmt.Sprintf("%d seed(s), %d queryable", len(subjects), inputTally.ok))

	// 阶段 2：股权穿透。它既是品牌简称唯一能落成完整企业名的地方，也顺着对外投资与股东
	// 两个方向把集团里的其它公司加成新的种子；后面的阶段对这两类种子一视同仁。发现的
	// 公司数受 MaxEquityCompanies 约束，走几层受 EquityRounds 约束。
	subjects, equityLinks, equityIncomplete := s.runEquity(runCtx, recorder, budget, subjects, limits)
	run.Subjects = subjects
	run.Equity = equityLinks
	run.EquityCount = len(equityLinks)

	// 阶段 3：ICP 备案枚举。它产出的是域名，也就是后续扩展的输入；调用方直接给出的
	// 已确认根域名排在最前面，不会因为备案阶段失败就消失。
	domains := seedRootDomains(budget, recorder, subjects)
	icpDomains, icpIncomplete := s.runICP(runCtx, recorder, budget, subjects, limits)
	domains = dedupeOrdered(append(domains, icpDomains...))
	rootDomainsCapped := false
	if len(domains) > limits.MaxRootDomains {
		recorder.Uncertain(StageICP, UncertainBudgetExhausted, "root domains were capped at %d: %d more did not enter the later stages", limits.MaxRootDomains, len(domains)-limits.MaxRootDomains)
		domains = domains[:limits.MaxRootDomains]
		rootDomainsCapped = true
	}

	// 阶段 4：DNS。域名 → 地址，纯被动，但同样计次。
	assets := newAssetSet(budget)
	s.runDNS(runCtx, recorder, budget, domains, limits, assets, run.RunID)

	// 阶段 5+6：测绘引擎与可关闭的第三方来源。MaxRecursionRounds > 0 时这两块会
	// 多跑几轮：每轮把上一轮新发现的根域名当新种子再查一次。默认 0，所以不显式开启
	// 的部署只跑一轮，行为与从前完全一致。
	//
	// 每轮只查这一轮的新对象（roundDomains / roundSubjects）。把累计列表整个再发
	// 一遍的话，同一个域名和单位名会被反复重查——那是白烧预算，而且看不出来。
	//
	// 合并逻辑为零：assetSet 按去重键合并、Recorder 按阶段名累积证据，两者在这次
	// 运行里本来就只有一份，循环直接复用。预算也是共享的，MaxEngineSearches /
	// MaxHTTPRequests 自然封住多轮加起来的总量。
	queried := newOrderedSet()
	for _, domain := range domains {
		queried.add(domain)
	}
	roundDomains := domains
	roundSubjects := subjects
	feedbackSeeds := 0
	roundsRun := 0
	// 两个阶段的计数跨轮共用：Open/Close 每轮各调一次，只有一份汇报，它要说得是
	// 整次运行，不是最后一轮。
	engineTally := &stageTally{}
	externalTally := &stageTally{}
	for round := 0; round <= limits.MaxRecursionRounds; round++ {
		if round > 0 {
			// 期限或取消已经到了：再开一轮只会把"预算用尽"同一个原因重复记 R 遍，
			// 每一轮还都配一条 uncertain。查不下去就直接说明停在哪。
			if err := runCtx.Err(); err != nil {
				recorder.Uncertain(StageEngines, UncertainExecutionFailed, "recursion stopped after round %d: %v", round-1, err)
				break
			}
			if budget.Expired(s.now()) {
				budget.DeadlineExceeded(StageEngines)
				recorder.Uncertain(StageEngines, UncertainDeadlineReached, "recursion stopped after round %d: the run deadline was reached", round-1)
				break
			}
			// 搜索配额用完了：下一轮一次查询都发不出去，继续开轮只是把同一个截断
			// 重复记录。这里只认引擎搜索配额——外部来源走 HTTP 配额，那个在
			// runExternalSources 里自己会如实停下。
			if searchBudgetUsedUp(budget, limits) {
				recorder.Uncertain(StageEngines, UncertainBudgetExhausted, "recursion stopped after round %d: the engine search budget of %d is used up", round-1, limits.MaxEngineSearches)
				break
			}
			// 没有新域名就不开下一轮：重查一遍已经查过的域名是白烧预算。
			fresh := feedbackRootDomains(assets.list, queried, limits.MaxRootDomains)
			if len(fresh) == 0 {
				break
			}
			// 这一轮只查新域名，主体也只带这一轮回灌进来的那些（它们没有单位名，
			// 所以不会让 org 查询重跑一遍）。
			roundSubjects = nil
			for _, domain := range fresh {
				queried.add(domain)
				domains = append(domains, domain)
				seed := Subject{
					SubjectInput: SubjectInput{RootDomain: domain, Source: SourceEngineFeedback},
					Index:        len(subjects),
					Status:       SubjectReady,
					Reason:       fmt.Sprintf("root domain found in round %d and fed back as a new seed", round),
				}
				subjects = append(subjects, seed)
				roundSubjects = append(roundSubjects, seed)
				feedbackSeeds++
			}
			roundDomains = fresh
			recorder.Uncertain(StageEngines, UncertainOther, "round %d feeds %d new root domain(s) back as seeds: %s", round, len(fresh), strings.Join(fresh, ", "))
		}

		// 域名与单位名两类对象都查：股权阶段新发现的子公司常常只有单位名没有域名，
		// 只查域名的话它们一条引擎查询都发不出去。
		s.runEngines(runCtx, recorder, budget, roundDomains, roundSubjects, req, limits, assets, engineTally)

		// 阶段 6：可关闭的第三方来源。
		s.runExternalSources(runCtx, recorder, budget, req, roundDomains, limits, assets, externalTally)
		roundsRun++
	}
	run.Subjects = subjects
	run.RootDomains = domains

	SortAssets(assets.list)

	// 阶段 7：关联推断（纯本地）。
	relations, correlateErr := s.runCorrelate(recorder, budget, assets)
	if correlateErr != nil {
		recorder.Uncertain(StageCorrelate, UncertainExecutionFailed, "relation inference stopped early: %v", correlateErr)
	}

	usage := budget.Usage()
	run.Assets = assets.list
	run.AssetCount = len(assets.list)
	run.RootDomains = domains
	run.DedupeRate = DedupeRate(assets.received, len(assets.list))
	run.Relations = relations
	run.Stages = recorder.Stages()
	run.Budget = usage
	run.Uncertain = recorder.Uncertainties()
	run.Truncated = usage.Truncated || assets.truncated || equityIncomplete || icpIncomplete || rootDomainsCapped
	run.NextSteps = s.nextSteps(run)
	run.FinishedAt = s.now()
	run.Notes = append(run.Notes, fmt.Sprintf("dedupe: %d asset(s) received, %d kept after dedup by ip:port / ip / host", assets.received, len(assets.list)))
	if limits.MaxRecursionRounds == 0 {
		run.Notes = append(run.Notes, "recursion rounds 0: this run does not feed discovered assets back as new seeds")
	} else {
		run.Notes = append(run.Notes, fmt.Sprintf("recursion: %d round(s) run, %d new root domain(s) fed back as seeds (new domains are queried by the engine and external-source stages only; DNS runs once on the seeds from the ICP stage)", roundsRun, feedbackSeeds))
	}
	if s.store != nil {
		if err := s.store.Save(run); err != nil {
			// 落盘失败不该把已经拿到的结果丢掉，但要如实说出来。
			run.Notes = append(run.Notes, fmt.Sprintf("run record was not saved: %v", err))
		} else {
			run.Notes = append(run.Notes, fmt.Sprintf("run record saved under %s", s.store.Path()))
		}
	}
	return run, nil
}

// runICP 枚举备案记录里的域名，返回去重后的根域名，以及"这次只翻到上游列表的一个前缀"。
// 它是唯一一个"翻页"的阶段，也是唯一一个必须自己控制节奏的阶段：上游限流表现为无法
// 区分的空结果。翻页上限先到时阶段降级为 partial、差额写进 uncertain——提前停不等于覆盖
// 完整，上游报告的总量本身就是"还有多少没看"的证据。
func (s *Service) runICP(ctx context.Context, recorder *Recorder, budget *Budget, subjects []Subject, limits Limits) ([]string, bool) {
	tally := &stageTally{}
	if s.icp == nil || !s.icp.IsEnabled() {
		recorder.Close(StageICP, StageSkipped, "ICP query is not enabled in this deployment")
		return nil, false
	}
	rhythm := newThrottle(time.Duration(limits.ICPMinIntervalMS)*time.Millisecond, time.Duration(limits.ICPSleepCeilingMS)*time.Millisecond, s.now, s.sleep)
	recorder.Open(StageICP, fmt.Sprintf("enumerate web filings per subject, at most %d round(s) of %d page(s) of %d, starting at %d ms apart", limits.ICPScanRounds, limits.ICTPagesPerSubject, limits.ICPPageSize, limits.ICPMinIntervalMS))

	seen := newOrderedSet()
	probes := newLicenceProbes(recorder, budget, rhythm, tally, seen, limits)
	incomplete := false
	pagesFetched := 0
	// 把"轮 × 页"展平成一个请求序列：第 2 轮会从第 1 页重新开始。上游对同一个页码在不同
	// 时间返回不同的行，所以重扫一遍能把顺序漂移挪出来的记录捞进来。轮数默认 1，只有调用方
	// 显式加深才会多轮。
	type icpPageRef struct{ round, page int }
	plan := make([]icpPageRef, 0, limits.ICPScanRounds*limits.ICTPagesPerSubject)
	for round := 1; round <= limits.ICPScanRounds; round++ {
		for page := 1; page <= limits.ICTPagesPerSubject; page++ {
			plan = append(plan, icpPageRef{round: round, page: page})
		}
	}
	roundsRun := 0
	for _, subject := range subjects {
		if subject.Status != SubjectReady {
			continue
		}
		if subject.UnitName != "" {
			stop := false
			capped := false
			currentRound := 0
			subjectRounds := 0
			enumerated, roundEnumerated, reportedTotal := 0, 0, 0
			// observedWidth 是这一轮里实际见过的最宽一页，widthNoted 保证"上游没给满"
			// 这件事每个主体只说一次。
			observedWidth := 0
			widthNoted := false
			for index := 0; index < len(plan) && !stop; index++ {
				ref := plan[index]
				if ref.round != currentRound {
					currentRound = ref.round
					roundEnumerated = 0
					roundsRun++
					subjectRounds++
					if ref.round > 1 {
						recorder.Note(StageICP, "round %d for %q: this pass starts over from page 1 because the upstream reorders the same page over time, so another pass can surface rows the previous pass did not return", ref.round, subject.UnitName)
					}
				}
				page := ref.page
				if err := ctx.Err(); err != nil {
					recorder.Uncertain(StageICP, UncertainExecutionFailed, "ICP enumeration for %q stopped: %v", subject.UnitName, err)
					tally.failed++
					break
				}
				if budget.Expired(s.now()) {
					budget.DeadlineExceeded(StageICP)
					recorder.Uncertain(StageICP, UncertainDeadlineReached, "ICP enumeration for %q stopped at page %d: the run deadline was reached", subject.UnitName, page)
					tally.failed++
					break
				}
				if err := budget.Take(BudgetHTTPRequests, 1, StageICP); err != nil {
					recorder.Uncertain(StageICP, UncertainExecutionFailed, "ICP enumeration for %q stopped at page %d: %v", subject.UnitName, page, err)
					tally.failed++
					break
				}
				if err := rhythm.Wait(ctx); err != nil {
					recorder.Uncertain(StageICP, UncertainExecutionFailed, "ICP enumeration for %q stopped before page %d: %v", subject.UnitName, page, err)
					tally.failed++
					break
				}

				result, err := s.icp.Search(ctx, subject.UnitName, []string{"web"}, page, limits.ICPPageSize)
				if err != nil {
					recorder.Add(Evidence{Stage: StageICP, Kind: KindICPFiling, Source: SourceICP, Query: subject.UnitName, Outcome: "error", Detail: err.Error()})
					recorder.Uncertain(StageICP, UncertainExecutionFailed, "ICP query for %q page %d failed: %v", subject.UnitName, page, err)
					tally.failed++
					break
				}
				pagesFetched++
				filing := icpPageOutcome(result)
				outcome, domains, total := filing.outcome, filing.domains, filing.total
				recorder.Add(Evidence{
					Stage: StageICP, Kind: KindICPFiling, Source: SourceICP, Query: subject.UnitName,
					Outcome: outcome, Count: len(domains),
					Detail: fmt.Sprintf("page %d of %d, page_size %d, upstream total %d", page, limits.ICTPagesPerSubject, result.PageSize, total),
				})
				switch outcome {
				case string(icp.OutcomeOK):
					tally.ok++
					rhythm.Relax()
					probes.observeLicences(filing.licences)
					enumerated += len(domains)
					roundEnumerated += len(domains)
					if len(domains) > observedWidth {
						observedWidth = len(domains)
					}
					if total > reportedTotal {
						reportedTotal = total
					}
					for _, domain := range domains {
						if seen.seen[domain] {
							continue
						}
						if err := budget.Take(BudgetCandidates, 1, StageICP); err != nil {
							recorder.Uncertain(StageICP, UncertainExecutionFailed, "candidate domains stopped at %q: %v", domain, err)
							stop = true
							tally.failed++
							break
						}
						seen.add(domain)
					}
					if stop {
						break
					}
					// 覆盖判断按"观察到的页宽"算，而不是按请求的页宽：请求 40 条只回来
					// 20 条时，用请求值算会把列表的前一半当成全部。第一次对不上要说明。
					width := observedWidth
					if width < 1 {
						width = limits.ICPPageSize
					}
					if len(domains) < limits.ICPPageSize && width*page < total && !widthNoted {
						widthNoted = true
						recorder.Uncertain(StageICP, UncertainSampling, "ICP page %d for %q asked for %d record(s) and the upstream returned %d: the effective page width is narrower than requested, so covering the list takes more requests than planned and the coverage below is computed from the observed width", page, subject.UnitName, limits.ICPPageSize, len(domains))
					}
					covered := width*page >= total || roundEnumerated >= total
					if covered || len(domains) == 0 {
						if len(domains) == 0 && total > roundEnumerated {
							// 上游说有记录，这一页却一条域名都提不出来：后面的列表是未知，不是空。
							incomplete = true
							recorder.Uncertain(StageICP, UncertainUnverifiedEmpty, "ICP page %d for %q ended as ok with no extractable domain while the upstream reports %d record(s) for it: the remainder of the list is unknown", page, subject.UnitName, total)
						}
						// 翻完上游列表就收工，空页也停在这个主体上：两条都不需要再开新轮。页数上限
						// 先到的情形（covered 为假、页也不空）不在这里停，交给下一轮接着扫。
						stop = true
					}
				case string(icp.OutcomeEmptyUnverified):
					tally.failed++
					recorder.Uncertain(StageICP, UncertainUnverifiedEmpty, "ICP page %d for %q came back as an unverified empty list: the upstream returns 200 with zero rows both for a real no-match and when it silently suppresses a request, so this must not be read as 'no filing'", page, subject.UnitName)
					stop = true
				case string(icp.OutcomeRateLimited):
					tally.failed++
					rhythm.Penalize()
					recorder.Uncertain(StageICP, UncertainRateLimited, "ICP is rate limiting %q at page %d: this page was not answered, and the interval was raised to %s. Not an empty result", subject.UnitName, page, rhythm.Interval())
					stop = true
				case string(icp.OutcomeTimeout):
					tally.failed++
					recorder.Uncertain(StageICP, UncertainExecutionFailed, "ICP query for %q page %d timed out; the records behind this page are unknown", subject.UnitName, page)
					stop = true
				default:
					tally.failed++
					recorder.Uncertain(StageICP, UncertainExecutionFailed, "ICP query for %q page %d ended as %s; the records behind this page are unknown", subject.UnitName, page, outcome)
					stop = true
				}
				if ref.page == limits.ICTPagesPerSubject && !stop {
					// 这一轮翻到页数上限还没翻完：上游明确还有没看到的记录。
					capped = true
				}
			}
			if capped {
				// 页数上限先到了：上游明确还有没翻的记录，不能把它当成"翻完了"。
				incomplete = true
				remaining := reportedTotal - enumerated
				if remaining < 0 {
					remaining = 0
				}
				recorder.Uncertain(StageICP, UncertainBudgetExhausted, "ICP enumeration for %q stopped at the page cap of %d page(s) of %d per round after %d round(s): %d record(s) were read, %d the upstream reports, so the remaining %d are unknown rather than absent", subject.UnitName, limits.ICTPagesPerSubject, limits.ICPPageSize, subjectRounds, enumerated, reportedTotal, remaining)
			}
		}
		if subject.Licence != "" && !probes.request(subject.Licence) && subject.UnitName == "" && subject.RootDomain == "" {
			recorder.Uncertain(StageICP, UncertainOther, "the licence number on subject %q is not a recognisable filing licence, so nothing was queried for it: this is not an empty result", subject.Key())
		}
		if s.probeLicences(ctx, probes, subject) {
			incomplete = true
		}
	}
	if probes.probes > 0 {
		recorder.Note(StageICP, "licence recursion: %d probe(s) over %d base licence number(s) found %d domain(s) the subject queries did not return; each probe reads one page of one licence number", probes.probes, len(probes.bases.items), probes.found)
	}

	if pagesFetched > 1 {
		// 上游的翻页顺序不是稳定的：同一个 pageNum 在不同时间点返回过不同的行。一次连续
		// 翻页内部是自洽的（页与页不重叠），但合并去重出来的域名集合只能当"备案记录的
		// 一个抽样"，不能当稳定全集。
		recorder.Uncertain(StageICP, UncertainSampling, "%d ICP page(s) over %d round(s) were merged and deduped: the upstream returns a different ordering for the same pageNum at different times, so this domain set is a sample of the filings rather than a stable full list", pagesFetched, roundsRun)
	}
	status := tally.status()
	if incomplete && status == StageCompleted {
		// 只看了上游列表的一个前缀时，这个阶段不能说"完成了"。
		status = StagePartial
	}
	recorder.Close(StageICP, status, fmt.Sprintf("%d root domain(s) from %d subject(s)", len(seen.items), len(subjects)))
	return seen.items, incomplete
}

func (s *Service) subfinderAvailable() bool {
	return s != nil && s.subfinder != nil && s.subfinder.Available()
}

func (s *Service) dnsxAvailable() bool {
	return s != nil && s.dnsx != nil && s.dnsx.Available()
}

// enginesAvailable 把"门面已装配"和"部署真的允许至少一台引擎"分开。nil
// 允许列表是显式装配/测试用的不限制语义；空列表明确表示一台都不允许。
func (s *Service) enginesAvailable() bool {
	if s == nil || s.engines == nil {
		return false
	}
	return s.engineNames == nil || len(s.engineNames) > 0
}

// runDNS 先解析根域，再用 subfinder 扩充主机名、dnsx 批量解析。解析失败与工具
// 没有给出完整覆盖都是"这次不知道"，不是"没有地址"。
func (s *Service) runDNS(ctx context.Context, recorder *Recorder, budget *Budget, domains []string, limits Limits, assets *assetSet, runID string) {
	tally := &stageTally{}
	if s.resolver == nil {
		recorder.Close(StageDNS, StageSkipped, "no resolver is configured")
		return
	}
	if len(domains) == 0 {
		recorder.Close(StageDNS, StageSkipped, "no root domain reached this stage")
		return
	}
	recorder.Open(StageDNS, fmt.Sprintf("resolve up to %d root domain(s), enumerate subdomains when configured, and batch-resolve hosts with at most %d DNS lookup(s)", len(domains), limits.MaxDNSLookups))
	hosts := newOrderedSet()
	hostsPendingDNS := newOrderedSet()
	rootResolved := 0
	for _, domain := range domains {
		if err := ctx.Err(); err != nil {
			recorder.Uncertain(StageDNS, UncertainExecutionFailed, "DNS resolution stopped: %v", err)
			tally.failed++
			break
		}
		if err := budget.Take(BudgetDNSLookups, 1, StageDNS); err != nil {
			recorder.Uncertain(StageDNS, UncertainExecutionFailed, "DNS resolution stopped at %q: %v", domain, err)
			tally.failed++
			break
		}
		hosts.add(domain)
		addresses, err := s.resolver.LookupHost(ctx, domain)
		if err != nil {
			recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "dns", Query: domain, Outcome: "error", Detail: err.Error()})
			recorder.Uncertain(StageDNS, UncertainExecutionFailed, "DNS lookup for %q failed: %v. The addresses behind it are unknown", domain, err)
			tally.failed++
			continue
		}
		sorted := append([]string(nil), addresses...)
		sort.Strings(sorted)
		recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "dns", Query: domain, Outcome: "ok", Count: len(sorted)})
		tally.ok++
		rootResolved++
		for _, address := range sorted {
			assets.add(Asset{IP: address, Host: domain, Source: "dns"}, StageDNS)
		}
	}

	subdomainsAdded := 0
	if s.subfinder != nil {
		if !s.subfinder.Available() {
			tally.failed++
			recorder.Uncertain(StageDNS, UncertainToolUnavailable, "subfinder is configured but unavailable (binary missing or tool disabled): the subdomain part of DNS coverage is incomplete; the system resolver results above are still valid")
		} else {
			candidateBudgetExhausted := false
			for _, domain := range domains {
				if err := ctx.Err(); err != nil {
					recorder.Uncertain(StageDNS, UncertainExecutionFailed, "subdomain enumeration stopped: %v", err)
					tally.failed++
					break
				}
				if budget.Expired(s.now()) {
					budget.DeadlineExceeded(StageDNS)
					recorder.Uncertain(StageDNS, UncertainDeadlineReached, "subdomain enumeration stopped before %q: the run deadline was reached", domain)
					tally.failed++
					break
				}
				names, err := s.subfinder.Enumerate(ctx, domain)
				if err != nil {
					recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "subfinder", Query: domain, Outcome: "error", Detail: err.Error()})
					recorder.Uncertain(StageDNS, UncertainExecutionFailed, "subfinder enumeration for %q failed: %v. Subdomains behind it are unknown", domain, err)
					tally.failed++
					continue
				}
				returned := len(names)
				accepted := 0
				for _, raw := range names {
					host := normalizeSubdomain(raw, domain)
					if host == "" || hosts.seen[host] {
						continue
					}
					if err := budget.Take(BudgetCandidates, 1, StageDNS); err != nil {
						recorder.Uncertain(StageDNS, UncertainBudgetExhausted, "subdomain enumeration for %q stopped at %q: %v", domain, host, err)
						tally.failed++
						candidateBudgetExhausted = true
						break
					}
					hosts.add(host)
					hostsPendingDNS.add(host)
					accepted++
					subdomainsAdded++
				}
				recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "subfinder", Query: domain, Outcome: "ok", Count: accepted, Detail: fmt.Sprintf("%d subdomain(s) returned, %d accepted", returned, accepted)})
				if candidateBudgetExhausted {
					// 预算耗尽已经有自己的不确定项，不能再落到“上游成功返回空集”。
					break
				} else if returned == 0 {
					recorder.Uncertain(StageDNS, UncertainUnverifiedEmpty, "subfinder returned no subdomains for %q: an empty successful response is not proof that none exist", domain)
					tally.failed++
				} else if accepted == 0 {
					recorder.Uncertain(StageDNS, UncertainUnverifiedEmpty, "subfinder returned %d name(s) for %q but none was a usable non-wildcard subdomain: the subdomain set remains unknown", returned, domain)
					tally.failed++
				} else {
					tally.ok++
				}
			}
		}
	}

	if s.dnsx != nil {
		if !s.dnsx.Available() {
			tally.failed++
			if len(hostsPendingDNS.items) > 0 {
				recorder.Uncertain(StageDNS, UncertainToolUnavailable, "dnsx is configured but unavailable (binary missing or tool disabled): %d host(s) discovered by subfinder were not batch-resolved, so DNS coverage is incomplete", len(hostsPendingDNS.items))
			} else {
				recorder.Uncertain(StageDNS, UncertainToolUnavailable, "dnsx is configured but unavailable (binary missing or tool disabled): no host needed batch resolution, but the DNS tool channel is incomplete")
			}
		} else {
			pending := append([]string(nil), hostsPendingDNS.items...)
			remaining := remainingBudget(budget, BudgetDNSLookups)
			if remaining < len(pending) {
				recorder.Uncertain(StageDNS, UncertainBudgetExhausted, "dnsx was given only %d of %d host(s) because the DNS lookup budget of %d is exhausted: the remaining %d host(s) are unresolved", remaining, len(pending), limits.MaxDNSLookups, len(pending)-remaining)
				budget.Exhaust(BudgetDNSLookups, StageDNS)
				pending = pending[:remaining]
				tally.failed++
			}
			if len(pending) > 0 {
				resolved, err := s.dnsx.Resolve(ctx, pending)
				if err != nil {
					recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "dnsx", Query: describeBatch(pending), Outcome: "error", Detail: err.Error()})
					recorder.Uncertain(StageDNS, UncertainExecutionFailed, "dnsx batch resolution failed: %v. The addresses behind %d host(s) are unknown", err, len(pending))
					tally.failed++
				} else {
					// 只有 dnsx 真正执行并返回后才记账：启动失败、参数错误等没有
					// 产生 DNS 查询，不能让账本显示比实际负载更高的用量。
					if err := budget.Take(BudgetDNSLookups, len(pending), StageDNS); err != nil {
						recorder.Uncertain(StageDNS, UncertainExecutionFailed, "dnsx resolved %d host(s), but the DNS lookup budget could not record the batch: %v", len(pending), err)
						tally.failed++
					} else if len(resolved) == 0 {
						// dnsx 退出码为 0 只证明进程跑完，不证明每个主机都不存在。
						// 空输出可能是解析失败、上游超时或响应过滤，覆盖情况仍然是未知。
						recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "dnsx", Query: describeBatch(pending), Outcome: "empty", Count: 0})
						recorder.UncertainList(StageDNS, UncertainUnverifiedEmpty, "dnsx", pending,
							s.unresolvedHostsDetail(runID, pending, "dnsx completed but returned no address records for any of the requested hosts: an empty successful result is incomplete coverage, not proof that they have no DNS records"))
						tally.failed++
					} else {
						missing := make([]string, 0)
						for _, host := range pending {
							addresses := resolved[normalizeDNSHost(host)]
							if len(addresses) == 0 {
								missing = append(missing, host)
								continue
							}
							sorted := append([]string(nil), addresses...)
							sort.Strings(sorted)
							recorder.Add(Evidence{Stage: StageDNS, Kind: KindDNSRecord, Source: "dnsx", Query: host, Outcome: "ok", Count: len(sorted)})
							tally.ok++
							for _, address := range sorted {
								assets.add(Asset{IP: address, Host: host, Source: "dnsx"}, StageDNS)
							}
						}
						if len(missing) > 0 {
							tally.failed++
							recorder.UncertainList(StageDNS, UncertainUnverifiedEmpty, "dnsx", missing,
								s.unresolvedHostsDetail(runID, missing, "dnsx returned no address for some of the requested hosts: a missing answer is incomplete coverage, not proof that the host has no DNS record"))
						}
					}
				}
			}
		}
	} else if len(hostsPendingDNS.items) > 0 {
		tally.failed++
		recorder.Uncertain(StageDNS, UncertainToolUnavailable, "%d host(s) discovered by subfinder were not batch-resolved because dnsx is not configured: their addresses are unknown", len(hostsPendingDNS.items))
	}

	status := tally.status()
	recorder.Close(StageDNS, status, fmt.Sprintf("%d of %d root domain(s) resolved; %d subdomain(s) added; %d host(s) accumulated", rootResolved, len(domains), subdomainsAdded, len(hosts.items)))
}

// unresolvedHostsDetail 把未解析主机清单落盘（有 Store 时），返回 uncertain 的
// detail 文案。没有 Store 时只说明清单没有记录——样本仍在不确定项的 Sample 里。
func (s *Service) unresolvedHostsDetail(runID string, hosts []string, headline string) string {
	if s.store == nil {
		return headline + " The full host list was not recorded: no persistence directory is configured."
	}
	path, err := s.store.SaveArtifact(runID, "dnsx-unresolved-hosts", hosts)
	if err != nil {
		return fmt.Sprintf("%s The full host list could not be saved: %v", headline, err)
	}
	return fmt.Sprintf("%s The full host list (%d host(s)) is saved at %s", headline, len(hosts), path)
}

// nextSteps 按这次运行的结局给出建议动作。每条都说清做什么、为什么、代价是什么；
// 它们是提示不是授权，调用方（AI）自己判断要不要做。
func (s *Service) nextSteps(run *RunResult) []string {
	var steps []string
	if run.Truncated {
		steps = append(steps, "This run stopped at a budget, a cap or the deadline (truncated=true): the result is a sample, not the full picture. Raise the relevant limit within the deployment-configured ceiling (CLI flags or recon config) or narrow the seed, then re-run to extend coverage.")
	}
	for _, entry := range run.Uncertain {
		if entry.Kind == UncertainAuthForbidden || entry.Kind == UncertainInvalidCredential || entry.Kind == UncertainQuotaExhausted {
			steps = append(steps, "Some engines could not answer (auth/credential/quota): engine coverage for those targets is unknown until the credential is fixed or a higher tier permits the query. Run the self_check skill (or `unimap-cli doctor`) for per-credential status, then re-run.")
			break
		}
	}
	dnsOnly := 0
	for _, asset := range run.Assets {
		if asset.Port == 0 && (asset.Source == "dns" || asset.Source == "dnsx") {
			dnsOnly++
		}
	}
	if dnsOnly > 0 {
		steps = append(steps, fmt.Sprintf("%d asset(s) carry only a host/address from DNS: liveness is unknown. The check_reachability skill (POST /api/v2/reachability/check) can verify them — it sends real DNS and HTTP probes to those targets, so make sure that stays inside your authorisation.", dnsOnly))
	}
	for _, subject := range run.Subjects {
		if subject.Status == SubjectNeedsResolution {
			steps = append(steps, "Some seeds are needs_resolution: a brand keyword cannot be matched character-exactly by the upstreams. Resolve it into a complete registered name via the company-data channel (recon.equity_enabled + fengniao.enabled, skill query_company), or pass complete unit names / root domains instead.")
			break
		}
	}
	return steps
}
