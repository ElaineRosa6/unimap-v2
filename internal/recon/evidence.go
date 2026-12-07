package recon

import (
	"fmt"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
)

// StageName 是实体扩展工作流的阶段名。顺序固定：输入 → 股权穿透 → ICP → DNS →
// 测绘引擎 → 外部来源 → 关联推断。阶段是给"这条结论怎么来的"用的，不是内部
// 实现细节。
type StageName string

const (
	StageInput     StageName = "input"
	StageEquity    StageName = "equity"
	StageICP       StageName = "icp"
	StageDNS       StageName = "dns"
	StageEngines   StageName = "engines"
	StageExternal  StageName = "external_sources"
	StageCorrelate StageName = "correlate"
)

// stageOrder 是阶段在返回体里的固定顺序。
var stageOrder = []StageName{StageInput, StageEquity, StageICP, StageDNS, StageEngines, StageExternal, StageCorrelate}

// StageStatus 说明一个阶段完成到什么程度。
type StageStatus string

const (
	// StageCompleted：这个阶段的来源都答了。
	StageCompleted StageStatus = "completed"
	// StagePartial：部分来源答了，部分失败、被限流或没跑到；结论只覆盖已答的部分。
	StagePartial StageStatus = "partial"
	// StageSkipped：这个阶段没执行，原因写在 summary 里（没配置、调用方没开、无输入）。
	StageSkipped StageStatus = "skipped"
	// StageFailed：这个阶段整体没拿到东西。
	StageFailed StageStatus = "failed"
)

// EvidenceKind 是证据类型。它说明这条来源记录是哪种产出，便于调用方按类型过滤。
type EvidenceKind string

const (
	KindSubjectInput      EvidenceKind = "subject_input"
	KindEquityLink        EvidenceKind = "equity_link"
	KindICPFiling         EvidenceKind = "icp_filing"
	KindDNSRecord         EvidenceKind = "dns_record"
	KindEngineSearch      EvidenceKind = "engine_search"
	KindExternalLookup    EvidenceKind = "external_lookup"
	KindRelationInference EvidenceKind = "relation_inference"
)

// Evidence 是一条可追溯的来源记录：哪个来源、哪条查询、什么时候、结果如何。
// 没有来源的结论不写进结果，所以每个阶段的产出都必须能落到这样一条上。
type Evidence struct {
	Stage StageName `json:"stage"`
	// Kind 是证据类型：icp_filing / dns_record / engine_search / subject_input /
	// relation_inference / external_lookup / equity_link。
	Kind EvidenceKind `json:"kind"`
	// Source 是具体来源：引擎名、"icp"、"dns"、"crt.sh" 或名单名。
	Source string `json:"source"`
	// Query 是这次调用的查询语句或关键词；外部名单这类没有查询时留空并说明。
	Query string `json:"query,omitempty"`
	// At 是这条证据产生的时间。
	At time.Time `json:"at"`
	// Outcome 是这次调用的结局（ok / rate_limited / timeout / error / skipped 等），
	// 取值来自产生它的来源本身，不在这里重新分类。
	Outcome string `json:"outcome"`
	// Count 是这条证据带回的条目数；0 只有在 outcome 为 ok 时才代表"确实没有"。
	Count int `json:"count"`
	// Detail 是人读的补充说明。
	Detail string `json:"detail,omitempty"`
}

// UncertaintyKind 是不确定项的机器可读分类。调用方（AI）按它决定下一步
// （抬上限 / 换凭据 / 等退避 / 补装工具），不需要解析 Detail 里的文案。
type UncertaintyKind string

const (
	// UncertainBudgetExhausted：某项预算或上限先到了，还有没拿到的部分。
	UncertainBudgetExhausted UncertaintyKind = "budget_exhausted"
	// UncertainDeadlineReached：运行期限先到了。
	UncertainDeadlineReached UncertaintyKind = "deadline_reached"
	// UncertainRateLimited：上游在限流，退避后重试可能拿到。
	UncertainRateLimited UncertaintyKind = "rate_limited"
	// UncertainQuotaExhausted：这把凭据还有效，但额度/余额用完了。
	UncertainQuotaExhausted UncertaintyKind = "quota_exhausted"
	// UncertainUnverifiedEmpty：上游答了"空"，与"确实没有"不可区分。
	UncertainUnverifiedEmpty UncertaintyKind = "unverified_empty"
	// UncertainAuthForbidden：凭据被认，但这一档位/权限发不了这个查询，查询根本没发出。
	UncertainAuthForbidden UncertaintyKind = "auth_forbidden"
	// UncertainInvalidCredential：凭据被上游判无效，换一把可能有用。
	UncertainInvalidCredential UncertaintyKind = "invalid_credential"
	// UncertainToolUnavailable：本地工具缺失或未启用，这一路覆盖不完整。
	UncertainToolUnavailable UncertaintyKind = "tool_unavailable"
	// UncertainExecutionFailed：执行失败、超时或读不懂上游，重试可能有用。
	UncertainExecutionFailed UncertaintyKind = "execution_failed"
	// UncertainSampling：拿到的集合是抽样（上游同一页在不同时间返回不同顺序），
	// 不是稳定全集。
	UncertainSampling UncertaintyKind = "sampling"
	// UncertainOther：不属于以上任何一类，原因看 Detail。
	UncertainOther UncertaintyKind = "other"
)

// UncertaintySampleLimit 是列表类不确定项内联的样本上限。完整清单不拼进
// 返回体——那会以调用方（AI）的上下文为代价重复携带机器可再生的数据；样本
// 说明形状，清单落盘（有 Store 时）或按计数理解。
const UncertaintySampleLimit = 5

// Uncertainty 是一条结构化的不确定项："这次没拿到可靠答案"的原因、类型与量级。
type Uncertainty struct {
	// Kind 是机器可读分类，取值见 UncertaintyKind。
	Kind UncertaintyKind `json:"kind"`
	// Stage 是产生它的阶段；只出现在顶层汇总里（阶段自己的列表不重复写）。
	Stage StageName `json:"stage,omitempty"`
	// Source 是具体来源：引擎名、"dns"、"subfinder"、"dnsx"、"icp"、"input"……
	Source string `json:"source,omitempty"`
	// Count 是受影响的条目数（被截断的种子数、未解析的主机数……）。0 表示不按
	// 条目计（比如"工具没装"这种整体性缺失）。
	Count int `json:"count,omitempty"`
	// Sample 是受影响条目的样本（至多 UncertaintySampleLimit 个）；列表类不确定项
	// 只内联样本，完整清单见 Detail 里的落盘路径（如果有）。
	Sample []string `json:"sample,omitempty"`
	// Detail 是人读的补充说明。不再携带完整清单。
	Detail string `json:"detail,omitempty"`
}

// Stage 是一个阶段的汇总：状态、起止时间、证据与不确定项。
type Stage struct {
	Name       StageName   `json:"name"`
	Status     StageStatus `json:"status"`
	StartedAt  time.Time   `json:"started_at"`
	FinishedAt time.Time   `json:"finished_at"`
	Summary    string      `json:"summary,omitempty"`
	Evidence   []Evidence  `json:"evidence"`
	// Uncertain 是"这次没拿到可靠答案"的原因；上游限流导致的空结果一定在这里。
	Uncertain []Uncertainty `json:"uncertain,omitempty"`
	Notes     []string      `json:"notes,omitempty"`
}

// Recorder 按阶段收集证据与不确定项。它不是并发安全的：一次运行是串行的
// （ICP 并发 1、引擎逐个发），这也是预算能被如实计量的前提。
type Recorder struct {
	stages map[StageName]*Stage
	now    func() time.Time
}

// NewRecorder 建一个记录器；now 为 nil 时用 time.Now。
func NewRecorder(now func() time.Time) *Recorder {
	if now == nil {
		now = time.Now
	}
	return &Recorder{stages: make(map[StageName]*Stage, len(stageOrder)), now: now}
}

// Open 开始一个阶段。
func (r *Recorder) Open(name StageName, summary string) {
	stage := r.stage(name)
	stage.StartedAt = r.now()
	stage.Status = StagePartial
	stage.Summary = summary
}

// Close 结束一个阶段并写下它的状态。没有 Open 过的阶段也能直接 Close：
// skipped 阶段就是这种形态（开始与结束都在同一瞬间）。
func (r *Recorder) Close(name StageName, status StageStatus, summary string) {
	stage := r.stage(name)
	if stage.StartedAt.IsZero() {
		stage.StartedAt = r.now()
	}
	stage.FinishedAt = r.now()
	stage.Status = status
	if summary != "" {
		stage.Summary = summary
	}
}

// Add 记一条证据。At 为零时用当前时间，不留下没有时间的来源。
func (r *Recorder) Add(evidence Evidence) {
	if evidence.At.IsZero() {
		evidence.At = r.now()
	}
	stage := r.stage(evidence.Stage)
	stage.Evidence = append(stage.Evidence, evidence)
}

// Uncertain 记一条不确定项。上游限流、超时、凭据缺失这类"没拿到答案"都走这里，
// 它们和"确实没有"是两回事。kind 让调用方不必解析文案就能分类。
func (r *Recorder) Uncertain(name StageName, kind UncertaintyKind, format string, args ...interface{}) {
	stage := r.stage(name)
	stage.Uncertain = append(stage.Uncertain, Uncertainty{
		Kind:   kind,
		Detail: fmt.Sprintf(format, args...),
	})
}

// UncertainList 记一条带量级与样本的列表类不确定项：items 是受影响的完整清单，
// 这里只内联样本，完整清单由调用方决定是否落盘（落盘路径写在 detail 里）。
func (r *Recorder) UncertainList(name StageName, kind UncertaintyKind, source string, items []string, detail string) {
	stage := r.stage(name)
	entry := Uncertainty{
		Kind:   kind,
		Source: source,
		Count:  len(items),
		Detail: detail,
	}
	entry.Sample, _ = sampleOf(items)
	stage.Uncertain = append(stage.Uncertain, entry)
}

// sampleOf 取列表样本与被省略的数量。
func sampleOf(items []string) (sample []string, omitted int) {
	if len(items) <= UncertaintySampleLimit {
		return items, 0
	}
	return append([]string(nil), items[:UncertaintySampleLimit]...), len(items) - UncertaintySampleLimit
}

// describeBatch 是批量调用在证据 Query 字段里的表达方式：数量 + 样本 + 省略数。
// 完整清单不进证据——那会以调用方（AI）的上下文为代价重复携带可再生的数据。
func describeBatch(items []string) string {
	if len(items) == 0 {
		return "0 host(s)"
	}
	sample, omitted := sampleOf(items)
	shown := strings.Join(sample, ", ")
	if omitted > 0 {
		return fmt.Sprintf("%d host(s): %s, … (+%d more)", len(items), shown, omitted)
	}
	return fmt.Sprintf("%d host(s): %s", len(items), shown)
}

// engineUncertaintyKind 把引擎适配器的凭据结论翻成不确定项分类。没有分类可用
// （老适配器或非凭据错误）时按执行失败处理，不说得比知道的更多。
func engineUncertaintyKind(errorKind string) UncertaintyKind {
	switch engine.CredentialFailureKind(errorKind) {
	case engine.FailureInvalidCredential:
		return UncertainInvalidCredential
	case engine.FailureForbidden:
		return UncertainAuthForbidden
	case engine.FailureRateLimited:
		return UncertainRateLimited
	case engine.FailureQuotaExhausted:
		return UncertainQuotaExhausted
	default:
		return UncertainExecutionFailed
	}
}

// icpUncertaintyKind 把 ICP 上游的分组结局翻成不确定项分类。canceled 描述的是
// 这次运行结束而不是上游出错，归到 deadline_reached。
func icpUncertaintyKind(outcome string) UncertaintyKind {
	switch icp.GroupOutcome(outcome) {
	case icp.OutcomeRateLimited:
		return UncertainRateLimited
	case icp.OutcomeEmptyUnverified:
		return UncertainUnverifiedEmpty
	case icp.OutcomeCanceled:
		return UncertainDeadlineReached
	default:
		return UncertainExecutionFailed
	}
}

// Note 记一条备注（不是不确定项，也不改变阶段状态）。
func (r *Recorder) Note(name StageName, format string, args ...interface{}) {
	stage := r.stage(name)
	stage.Notes = append(stage.Notes, fmt.Sprintf(format, args...))
}

// Stages 按固定顺序返回全部阶段，未出现的阶段补成 skipped。
func (r *Recorder) Stages() []Stage {
	stages := make([]Stage, 0, len(stageOrder))
	for _, name := range stageOrder {
		stage, ok := r.stages[name]
		if !ok {
			stages = append(stages, Stage{Name: name, Status: StageSkipped, Evidence: []Evidence{}})
			continue
		}
		if stage.Evidence == nil {
			stage.Evidence = []Evidence{}
		}
		stages = append(stages, *stage)
	}
	return stages
}

// Uncertainties 汇总所有阶段的不确定项，按阶段顺序排列；每条带上所属阶段。
func (r *Recorder) Uncertainties() []Uncertainty {
	notes := make([]Uncertainty, 0, 4)
	for _, stage := range r.Stages() {
		for _, entry := range stage.Uncertain {
			entry.Stage = stage.Name
			notes = append(notes, entry)
		}
	}
	return notes
}

func (r *Recorder) stage(name StageName) *Stage {
	stage, ok := r.stages[name]
	if !ok {
		stage = &Stage{Name: name, Status: StagePartial, Evidence: []Evidence{}}
		r.stages[name] = stage
	}
	return stage
}
