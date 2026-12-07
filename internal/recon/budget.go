package recon

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 预算名。决议 §6 的首版试运行配置就是这些上限的来源；每一项都是"这次运行最多
// 花多少"，不是"性能目标"。
const (
	BudgetHTTPRequests   = "http_requests"
	BudgetEngineSearches = "engine_searches"
	BudgetDNSLookups     = "dns_lookups"
	BudgetCandidates     = "candidates"
	BudgetAssets         = "assets"
	BudgetRelations      = "relations"
)

// ErrBudgetExhausted 表示这次运行用完了某一项预算。调用方拿到的是部分结果加原因，
// 不是"跑完了"：截断永远不等于全量完成。
var ErrBudgetExhausted = errors.New("recon budget exhausted")

// Limits 是一次实体扩展运行的各项上限与超时。零值字段按 DefaultLimits 补齐。
type Limits struct {
	// MaxSubjects 是单任务已确认主体数上限。
	MaxSubjects int
	// ICTPagesPerSubject 是单个主体每轮的 ICP 分页请求数上限。
	ICTPagesPerSubject int
	// ICPPagesHardMax 是单轮翻页深度能到达的硬上限：默认 5 页只覆盖上游列表的一小段，
	// 所以要留一个显式加深的口子，但最多到这里。
	ICPPagesHardMax int
	// ICPPageSize 是默认页宽，ICPPageSizeMax 是允许显式选择的最大页宽。
	ICPPageSize    int
	ICPPageSizeMax int
	// ICPMinIntervalMS 是同一运行里两次 ICP 上游请求之间的最小间隔（毫秒）。
	// 上游限流表现为无法与"确实没有备案"区分的空结果，所以默认比客户端自带的
	// 1 秒更慢；被限流后继续翻倍退避。
	ICPMinIntervalMS int
	// ICPSleepCeilingMS 是退避间隔上限，到顶后不再继续翻倍。
	ICPSleepCeilingMS int
	// ICPScanRounds 是备案列表的扫描轮数：上游对同一个页码在不同时间返回不同的行，
	// 多扫一轮取并集能补上第一轮没看到的记录；ICPScanRoundsMax 是它的硬上限。
	ICPScanRounds    int
	ICPScanRoundsMax int
	// ICPLicenceVariants 是每个备案基号要试的服务序号个数：基号本身再加 -1 … -N。
	// 上游按字符精确匹配，同一家单位的其它网站只能靠逐个试服务序号捞出来。
	// ICPLicenceProbes 是一次运行里这种探测的总次数上限：它和翻页共用 HTTP 预算，
	// 所以必须单独封顶，否则一个备案号多的主体能把后面的阶段饿死。
	ICPLicenceVariants int
	ICPLicenceProbes   int
	// EnginePageSize 是引擎阶段每台引擎每次取多少条。默认值见
	// DefaultEnginePageSize；它和 MaxAssets 一起决定一次引擎查询的开销。
	EnginePageSize int
	// EquityRounds 是股权穿透往两个方向各走几层：1 层就是母与子各一级（孙公司要
	// 2 层）。每多一层都要多查一遍 B2/B4，所以默认只走一层，可以往上调，最多到
	// EquityRoundsMax：调深不调宽——每层的公司数仍受 MaxEquityCompanies 约束。
	EquityRounds    int
	EquityRoundsMax int
	// MaxEquityCompanies 是一次运行里股权穿透最多接纳多少家公司（含种子本身）：
	// 它同时限制"往树里加新的种子"和"对哪些公司取 B2/B4"。这个数是乘进去的——
	// 每家公司两个维度、每个维度最多 5 条记录，所以单次请求夹在配置值上，
	// 要更宽由部署方抬配置值。
	MaxEquityCompanies int
	// MaxRootDomains 是进入后续扩展的根域名上限。
	MaxRootDomains int
	// MaxCandidates 是去重候选域名/主机名上限。
	MaxCandidates int
	// MaxAssets 是服务资产结果上限。
	MaxAssets int
	// MaxHTTPRequests 是外部 HTTP 请求总数（含鉴权、配额、分页、失败尝试与重试）。
	MaxHTTPRequests int
	// MaxEngineSearches 是测绘搜索请求上限，包含在 MaxHTTPRequests 之内。
	MaxEngineSearches int
	// MaxDNSLookups 是 recon 发起解析的逻辑主机数上限。系统解析器与 dnsx
	// 路径都按每个主机名计 1 次；recon 禁止 dnsx 内部重试，避免账本与实际
	// DNS 报文数不可核对。
	MaxDNSLookups int
	// MaxRecursionRounds 是回灌轮数：把这一轮新发现的根域名当成新种子再查一轮。
	// 0 表示关闭——默认值就是 0，所以不部署方显式开启的部署行为与从前完全一致。
	MaxRecursionRounds int
	// Deadline 是单次运行期限；各来源仍有更短的自身超时。
	Deadline time.Duration `json:"-"`
}

// MarshalJSON 把 Deadline 写成秒。默认的 time.Duration 会序列化成裸纳秒数，
// 那在返回体里既读不懂，也容易和"毫秒"混淆。
func (l Limits) MarshalJSON() ([]byte, error) {
	type alias Limits
	return json.Marshal(struct {
		alias
		DeadlineSeconds int `json:"deadline_seconds"`
	}{
		alias:           alias(l),
		DeadlineSeconds: int(l.Deadline / time.Second),
	})
}

// DefaultLimits 是决议 §6「后续 Recon 首版试运行配置」的表值。它只用于小规模
// 试运行，不保证覆盖大型集团；达到任何一项就返回部分结果与原因。
//
// 两处与 §6 表值的偏差来自实测：页宽取适配器上限 40（§6 写 20）、ICP 最小间隔
// 取 3 秒（§6 写 2 秒）。同一个主体的备案列表实测 1691 条 / 85 页，页宽 20 时要
// 85 次请求，页宽 40 只要 43 次；而上游一分钟只允许 20 次，所以"页宽翻倍 + 间隔
// 3 秒"是同一件事的两半：请求数减半，节奏正好卡在许可速率上。
func DefaultLimits() Limits {
	return Limits{
		MaxSubjects:        1,
		ICTPagesPerSubject: 5,
		ICPPagesHardMax:    200,
		ICPPageSize:        40,
		ICPPageSizeMax:     40,
		ICPMinIntervalMS:   3000,
		ICPSleepCeilingMS:  30000,
		ICPScanRounds:      1,
		ICPScanRoundsMax:   3,
		// 5 个服务序号 × 1 个主体 + 基号本身，最坏 6 次请求；实测一份名单里同一家单位
		// 往往只有几个网站。总探测数封在 20 次：那是 HTTP 预算的五分之一，剩下的留给
		// 翻页、引擎与外部来源。
		ICPLicenceVariants: 5,
		ICPLicenceProbes:   20,
		EnginePageSize:     DefaultEnginePageSize,
		// 默认只走一层（母、子各一级），最多能调到 3 层；一次运行最多接纳 5 家
		// 公司。5 是按"两家维度各一次请求、公司数就是请求数"定的：5 家公司最坏
		// 10 次维度请求，加搜索也不超过 HTTP 预算的四分之一。
		EquityRounds:       1,
		EquityRoundsMax:    3,
		MaxEquityCompanies: 5,
		MaxRootDomains:     20,
		MaxCandidates:      1000,
		MaxAssets:          2000,
		MaxHTTPRequests:    100,
		MaxEngineSearches:  20,
		MaxDNSLookups:      1000,
		MaxRecursionRounds: 0,
		Deadline:           600 * time.Second,
	}
}

// WithDefaults 用内置默认值补齐未设置的字段。只有确实写了的更小值会生效，
// 因此"把手写的 0 或负值当成没写"是这里唯一的隐式行为，写在注释里而不是靠猜。
func (l Limits) WithDefaults() Limits {
	defaults := DefaultLimits()
	merge := func(value, fallback int) int {
		if value <= 0 {
			return fallback
		}
		return value
	}
	l.MaxSubjects = merge(l.MaxSubjects, defaults.MaxSubjects)
	l.ICTPagesPerSubject = merge(l.ICTPagesPerSubject, defaults.ICTPagesPerSubject)
	l.ICPPagesHardMax = merge(l.ICPPagesHardMax, defaults.ICPPagesHardMax)
	l.ICPPageSize = merge(l.ICPPageSize, defaults.ICPPageSize)
	l.ICPPageSizeMax = merge(l.ICPPageSizeMax, defaults.ICPPageSizeMax)
	l.ICPMinIntervalMS = merge(l.ICPMinIntervalMS, defaults.ICPMinIntervalMS)
	l.ICPSleepCeilingMS = merge(l.ICPSleepCeilingMS, defaults.ICPSleepCeilingMS)
	l.ICPScanRounds = merge(l.ICPScanRounds, defaults.ICPScanRounds)
	l.ICPScanRoundsMax = merge(l.ICPScanRoundsMax, defaults.ICPScanRoundsMax)
	l.ICPLicenceVariants = merge(l.ICPLicenceVariants, defaults.ICPLicenceVariants)
	l.ICPLicenceProbes = merge(l.ICPLicenceProbes, defaults.ICPLicenceProbes)
	l.EnginePageSize = merge(l.EnginePageSize, defaults.EnginePageSize)
	l.EquityRounds = merge(l.EquityRounds, defaults.EquityRounds)
	l.EquityRoundsMax = merge(l.EquityRoundsMax, defaults.EquityRoundsMax)
	l.MaxEquityCompanies = merge(l.MaxEquityCompanies, defaults.MaxEquityCompanies)
	l.MaxRootDomains = merge(l.MaxRootDomains, defaults.MaxRootDomains)
	l.MaxCandidates = merge(l.MaxCandidates, defaults.MaxCandidates)
	l.MaxAssets = merge(l.MaxAssets, defaults.MaxAssets)
	l.MaxHTTPRequests = merge(l.MaxHTTPRequests, defaults.MaxHTTPRequests)
	l.MaxEngineSearches = merge(l.MaxEngineSearches, defaults.MaxEngineSearches)
	l.MaxDNSLookups = merge(l.MaxDNSLookups, defaults.MaxDNSLookups)
	if l.MaxRecursionRounds < 0 {
		l.MaxRecursionRounds = 0
	}
	if l.Deadline <= 0 {
		l.Deadline = defaults.Deadline
	}
	return l
}

// Narrow 决定单次运行真正生效的上限：调用方可以调小，也可以上调，但都夹在
// 部署配置值与内置默认值之间。
//
// 口径是"部署方定天花板，调用方定用多少"：WithDefaults() 之后的 limits.X 就是
// 部署配置值（配置没写这一项时是内置默认值），它同时是这一项的上限。所以调用方
// 要把某项抬高，前提是部署方先把配置值抬高——单次请求永远无法越过配置。
// 默认值仍然是保守起步的那一套，因此不改配置的部署行为与从前完全一致。
//
// 三个例外是翻页深度、扫描轮数与股权穿透层数（MaxICPPages / ICPRounds /
// EquityRounds）：它们另有独立的部署硬上限（ICPPagesHardMax / ICPScanRoundsMax /
// EquityRoundsMax），所以配置值可以停在"默认只翻一小段"，而调用方仍能调到硬上限。
// 默认值只翻上游列表的一小段、只走一层股权，"翻得更全一点"与"往外多走一层"是实测
// 计量之后才敢开的口子——开口子的同时不放松节流，也不突破 HTTP 预算与运行期限。
func (l Limits) Narrow(req Request) Limits {
	// raiseOrLower 是新的默认口径：请求值有效就取请求值，否则取配置值，再夹到
	// 上限。上限传 limits.X 本身——配置没写时内置默认值就是天花板。
	raiseOrLower := func(requested, configured int) int {
		return boundedChoice(requested, configured, configured)
	}
	limits := l.WithDefaults()
	limits.MaxSubjects = raiseOrLower(req.MaxSubjects, limits.MaxSubjects)
	// 股权穿透的层数可以往上调，最大到部署硬上限 EquityRoundsMax；接纳多少家
	// 公司夹在配置值上（默认 5）。
	limits.EquityRounds = boundedChoice(req.EquityRounds, limits.EquityRounds, limits.EquityRoundsMax)
	limits.MaxEquityCompanies = raiseOrLower(req.MaxEquityCompanies, limits.MaxEquityCompanies)
	limits.MaxRootDomains = raiseOrLower(req.MaxRootDomains, limits.MaxRootDomains)
	// 翻页深度与扫描轮数可以往上调，但最多到部署的硬上限。默认的
	// 5 页 × 20 条只覆盖上游列表的一小段（实测某单位名报 1691 条 / 85 页），所以留一个
	// 显式加深的口子；调深不等于调快——节流、HTTP 预算、候选上限与运行期限照旧约束。
	limits.ICTPagesPerSubject = boundedChoice(req.MaxICPPages, limits.ICTPagesPerSubject, limits.ICPPagesHardMax)
	limits.ICPScanRounds = boundedChoice(req.ICPRounds, limits.ICPScanRounds, limits.ICPScanRoundsMax)
	// 备案号递归的两个上限夹在配置值上：默认值本来就是"先试一点"，要更多由部署方
	// 改配置值，单次请求同样只能在那之内选。
	limits.ICPLicenceVariants = raiseOrLower(req.MaxICPLicenceVariants, limits.ICPLicenceVariants)
	limits.ICPLicenceProbes = raiseOrLower(req.MaxICPLicenceProbes, limits.ICPLicenceProbes)
	limits.MaxEngineSearches = raiseOrLower(req.MaxEngineSearches, limits.MaxEngineSearches)
	limits.MaxAssets = raiseOrLower(req.MaxAssets, limits.MaxAssets)
	limits.MaxHTTPRequests = raiseOrLower(req.MaxHTTPRequests, limits.MaxHTTPRequests)
	// 期限与其它上限同口径：请求值有效就取请求值，再夹到配置值。想跑更久同样要
	// 部署方先把 deadline_seconds 抬上去。
	if req.DeadlineSeconds > 0 {
		asked := time.Duration(req.DeadlineSeconds) * time.Second
		if asked > limits.Deadline {
			asked = limits.Deadline
		}
		limits.Deadline = asked
	}
	// 回灌轮数与其它上限同口径：请求值有效就取请求值，再夹到配置值。
	//
	// 它不走 raiseOrLower：那个助手底下限是 1（boundedChoice 把"没有上限"当成
	// 1），会把"部署没开回灌"悄悄变成"开一轮"。0 在这里是合法取值，所以单独夹。
	if req.RecursionRounds > 0 {
		asked := req.RecursionRounds
		if asked > limits.MaxRecursionRounds {
			asked = limits.MaxRecursionRounds
		}
		limits.MaxRecursionRounds = asked
	}
	return limits
}

// limitFor 返回某项预算的上限。
func (l Limits) limitFor(kind string) int {
	switch kind {
	case BudgetHTTPRequests:
		return l.MaxHTTPRequests
	case BudgetEngineSearches:
		return l.MaxEngineSearches
	case BudgetDNSLookups:
		return l.MaxDNSLookups
	case BudgetCandidates:
		return l.MaxCandidates
	case BudgetAssets:
		return l.MaxAssets
	case BudgetRelations:
		// 关联推断是本地计算，不消耗上游额度；上限沿用候选上限，避免返回体没有上界。
		return l.MaxCandidates
	default:
		return 0
	}
}

// Budget 记录一次运行已经花掉多少，并在超限时拒绝继续。
type Budget struct {
	limits    Limits
	used      map[string]int
	order     []string
	exhausted []string
	started   time.Time
	expired   bool
}

// NewBudget 建一份带上限的预算账本。
func NewBudget(limits Limits, started time.Time) *Budget {
	return &Budget{
		limits:  limits.WithDefaults(),
		used:    make(map[string]int, 6),
		started: started,
	}
}

// Take 申请 n 份预算。超限时返回 ErrBudgetExhausted，并记下"哪一项、在哪一阶段
// 用完"，调用方据此截断并如实上报，而不是继续把上游打穿。
func (b *Budget) Take(kind string, n int, stage StageName) error {
	if n <= 0 {
		return nil
	}
	limit := b.limits.limitFor(kind)
	if limit <= 0 {
		return nil
	}
	if _, seen := b.used[kind]; !seen {
		b.order = append(b.order, kind)
	}
	if b.used[kind]+n > limit {
		b.markExhausted(kind, limit, stage)
		return fmt.Errorf("%w: %s is capped at %d for one run (stage %s)", ErrBudgetExhausted, kind, limit, stage)
	}
	b.used[kind] += n
	return nil
}

// Exhaust 记下某项预算已经用尽，但不增加用量。调用方按剩余额度截断一批输入
// 时用它：被截掉的条目并没有真的消耗额度，账本必须仍然反映实际发送量。
func (b *Budget) Exhaust(kind string, stage StageName) {
	if b == nil {
		return
	}
	limit := b.limits.limitFor(kind)
	if limit <= 0 {
		return
	}
	b.markExhausted(kind, limit, stage)
}

// Expired 报告运行期限是否已到。到期不 panic、不丢结果：调用方把当前阶段标成
// partial 并返回已经拿到的部分。
func (b *Budget) Expired(now time.Time) bool {
	return now.Sub(b.started) >= b.limits.Deadline
}

// searchBudgetUsedUp 报告引擎搜索配额是否已经用光。
//
// 回灌轮次在开下一轮之前问一次：配额用完之后再开一轮，第一次查询就会撞上同一个
// 上限，于是同一个截断原因被重复记 R 遍、每遍还各配一条 uncertain。提前停就只记
// 一次，而且说的是"为什么不再往下查了"。
//
// 口径与 Take 一致：上限 <= 0 表示不设限，那种情况下永远不返回 true。
func searchBudgetUsedUp(budget *Budget, limits Limits) bool {
	if limits.MaxEngineSearches <= 0 {
		return false
	}
	return budget.Used(BudgetEngineSearches) >= limits.MaxEngineSearches
}

// DeadlineExceeded 记录一次"因为到期而停下"。
func (b *Budget) DeadlineExceeded(stage StageName) {
	if b.expired {
		return
	}
	b.expired = true
	b.exhausted = append(b.exhausted, fmt.Sprintf("deadline of %s reached in stage %s: this run returns partial results", b.limits.Deadline, stage))
}

func (b *Budget) markExhausted(kind string, limit int, stage StageName) {
	for _, existing := range b.exhausted {
		if strings.HasPrefix(existing, kind+" budget of ") {
			return
		}
	}
	b.exhausted = append(b.exhausted, fmt.Sprintf("%s budget of %d reached in stage %s", kind, limit, stage))
}

// Used 返回某项预算已用量。
func (b *Budget) Used(kind string) int { return b.used[kind] }

// Limits 返回生效的上限。
func (b *Budget) Limits() Limits { return b.limits }

// Usage 把账本整理成可返回的证据。
func (b *Budget) Usage() BudgetUsage {
	used := make(map[string]int, len(b.used))
	kinds := make([]string, 0, len(b.order))
	kinds = append(kinds, b.order...)
	for kind, value := range b.used {
		used[kind] = value
	}
	exhausted := append([]string(nil), b.exhausted...)
	return BudgetUsage{
		Limits:    b.limits,
		Used:      used,
		Kinds:     kinds,
		Exhausted: exhausted,
		Truncated: len(exhausted) > 0,
	}
}

// BudgetUsage 是一次运行的预算账目：上限、已用、以及被截断的原因。
type BudgetUsage struct {
	Limits Limits `json:"limits"`
	// Used 按预算名给出已用量；没碰过的项不出现（零消耗与"没有这项"不是一回事）。
	Used map[string]int `json:"used"`
	// Kinds 是出现过的预算名，按首次使用顺序排列，便于稳定输出。
	Kinds []string `json:"kinds"`
	// Exhausted 是人读的截断原因；它非空时 Truncated 为 true。
	Exhausted []string `json:"exhausted,omitempty"`
	// Truncated 表示这次运行没跑完：达到任何一项上限或运行期限都属于截断。
	Truncated bool `json:"truncated"`
}

// boundedChoice 取请求值（为正时）否则取配置值，再夹进 [1, ceiling]。它是翻页深度与扫描
// 轮数专用的取值方式：这两项可以往上调，硬上限对配置与调用方同时生效。
func boundedChoice(requested, configured, ceiling int) int {
	value := configured
	if requested > 0 {
		value = requested
	}
	if ceiling < 1 {
		ceiling = 1
	}
	if value < 1 {
		return 1
	}
	if value > ceiling {
		return ceiling
	}
	return value
}
