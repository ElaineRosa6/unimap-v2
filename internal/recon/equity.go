package recon

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
)

// 股权穿透（集团视图）。参考实现（自动化信息收集Skills 的模式 14）的做法是：先拿品牌名
// 去企业数据源做模糊搜索定主体，再顺着对外投资与股东两个方向一层层往外走，把母公司与
// 子公司收进同一棵带层级与持股比例的树。这里做的是同一件事，只是每一步都有上限、有
// 记账、失败如实上报。
//
// 四件不能想当然的事：
//
//   - 主体必须先确认。上游只认 entid，模糊搜索对简称会回一串候选；候选不唯一、或没有
//     一家与关键词一字不差时，这里不替调用方选主体——按简称猜主体是这家上游最容易查错
//     的地方，猜错的结果是把别人家的备案算到这家头上。
//   - 行里的字段名各维度不同，而且只有一部分有实测证据。B2 股东行的名字字段是 shaName、
//     比例是 fundedRatio（实测）；B4 对外投资的比例字段是 funderRatio（上游文档），名字
//     字段没有实测证据——所以名字按一组候选依次试，一个都没命中就把行里真实的字段名报
//     出来，把这一行记成"读不出来"，不当成"没有"。
//   - 股东行里自然人很常见。拿人名去查备案只会白花额度再换回一个"不确定的空结果"，
//     所以只按名字形态判断（见 looksLikeOrganisation），并且把这件事说清楚：那是启发式
//     规则，不是上游给的类型字段。
//   - 每条关系都带来源：哪家公司的哪个维度、什么关系、什么比例。没有来源的边不写。

// 股权穿透要读的两个维度，以及它们的字段名。名字字段给的是候选列表：上游没有一份
// "哪个维度用哪个字段"的权威表，实测只覆盖了 B1/B2。
const (
	dimensionInvestment   = "B4"
	dimensionShareholders = "B2"
	// matchTypeCompanyName 是上游 highlightNameType 里"命中的就是这家企业本身"的取值。
	// 其余取值（股东、别名之类）说明关键词落在候选的关联字段上。
	matchTypeCompanyName = "公司名称"
	// maxEquityCandidateNames 是候选列表在说明里最多列几个名字。
	maxEquityCandidateNames = 5
)

// EquityLink 是股权穿透里的一条母→子关系。方向固定为母→子，两条边都从被投/投资的方向
// 写出来，避免调用方自己去猜哪个字段是哪一端。
type EquityLink struct {
	// Level 是这条关系里新发现那一方的层级：种子是 1 层，它的子公司与持股它的股东都是
	// 2 层，再往外一层是 3 层。
	Level int `json:"level"`
	// Parent 与 Child 是这条关系的两端，母在前、子在后。
	Parent string `json:"parent"`
	Child  string `json:"child"`
	// Company 是这条关系里新发现的那家公司（子或母，看方向），也就是会被加成种子的一个。
	Company string `json:"company"`
	// Relation 是关系原值（对外投资 / 股东），SourceRef 是上游维度号（B4 / B2）。
	Relation  string `json:"relation"`
	SourceRef string `json:"source_ref"`
	// Stake 是上游给的持股比例原值：B4 读 funderRatio、B2 读 fundedRatio。上游没给就
	// 留空——不补 0，也不拿它去推算控制关系。
	Stake string `json:"stake,omitempty"`
	// SubjectAdded 为 true 表示这家公司也被加成了种子、会走后面的阶段；false 表示它只在
	// 关系里出现（名字不像企业形态、已经在树里，或公司数已达上限）。
	SubjectAdded bool `json:"subject_added"`
	// Source 是这条关系的来源标识，固定是风鸟。
	Source string `json:"source"`
}

// equityDirection 是穿透的一个方向：向下查对外投资（被投公司是子公司），向上查股东
// （持股方是母公司）。
type equityDirection struct {
	// version 是上游的维度号，也是写进 SourceRef 的取值。
	version string
	// relation 是关系原值，写进返回值与种子。
	relation string
	// summary 是这个方向的行在人读的说明里怎么称呼。
	summary string
	// downward 为 true 表示新发现的公司是被投公司。
	downward bool
	// nameFields 是行里公司名字段的候选，按优先级依次试。
	nameFields []string
	// stakeField 是持股比例字段名。
	stakeField string
}

var equityDirections = []equityDirection{
	{
		version: dimensionInvestment, relation: RelationInvestment,
		summary: "invested companies (对外投资)", downward: true,
		// entName 在 B1 实测过、name 是个通用兜底；B4 行自己的名字字段没有实测证据。
		nameFields: []string{"entName", "name"}, stakeField: "funderRatio",
	},
	{
		version: dimensionShareholders, relation: RelationShareholder,
		summary: "shareholders (股东)", downward: false,
		// shaName 是 B2 股东行的名字字段（实测）；个体股东也在这个字段里。
		nameFields: []string{"shaName", "entName", "name"}, stakeField: "fundedRatio",
	},
}

// equityNode 是穿透树里的一家待展开的公司。entid 为空表示还没定主体，展开前要先做一次
// 模糊搜索；种子那批的 entid 在定主体时已经拿到，所以不重复问。
type equityNode struct {
	name  string
	entid string
	level int
}

// equityWalk 是一次股权穿透的账本：树的成员、关系、以及各种"没接纳"的计数。它们分开
// 记，因为补救动作完全不同——树满是调上限，名字不像企业是判据问题，读不出来的行是
// 字段名问题，凭据失败要换 Key。
type equityWalk struct {
	service    *Service
	recorder   *Recorder
	budget     *Budget
	tally      *stageTally
	limits     Limits
	dimensions map[string]fengniao.Dimension
	links      []EquityLink
	// subjects 是穿透接纳的新种子，按发现顺序，来源/关系/比例原样带着。
	subjects []SubjectInput
	// seen 是树里已经有的公司名（含种子）。上游的名字就是它的主键：重名公司本来也无法
	// 区分，所以同一个名字不会接纳两次。
	seen      map[string]bool
	companies int
	// capped 是树满而没接纳的行数，notOrganisation 是名字不像企业形态的行数，
	// unreadable 是行里读不出公司名的条数。
	capped          int
	notOrganisation int
	unreadable      int
	// depthSkipped 是记在树里、但已到配置深度所以没有再往下查的公司数。
	depthSkipped int
	// incomplete 为 true 表示这次知道还有没拿到的部分（行读不出来、列表被截断、树满了）。
	incomplete bool
	// stopped 为 true 表示凭据/额度/取消这类"再问一遍还是同样结果"的失败，整条链停下。
	stopped    bool
	stopKind   UncertaintyKind
	stopReason string
}

// runEquity 做一次股权穿透：先把只有品牌简称的种子落成完整企业名，再顺着两个方向走有限
// 的层数，把新发现的公司加成种子。返回更新后的种子、关系列表，以及"知道还有没走完的部分"。
func (s *Service) runEquity(ctx context.Context, recorder *Recorder, budget *Budget, subjects []Subject, limits Limits) ([]Subject, []EquityLink, bool) {
	if s.company == nil || !s.company.IsEnabled() {
		recorder.Close(StageEquity, StageSkipped, "no company data channel is configured: brand keywords cannot be resolved and no parent or subsidiary is looked up")
		return subjects, []EquityLink{}, false
	}
	dimensions := make(map[string]fengniao.Dimension, len(equityDirections))
	for _, direction := range equityDirections {
		dimension, err := fengniao.ParseDimension(direction.version)
		if err != nil {
			// 维度号是本包写死的常量：取不到只可能是上游维度表被改坏了。那也要如实说
			// 出来，而不是静默降级成"这家公司没有股权数据"。
			recorder.Close(StageEquity, StageFailed, fmt.Sprintf("the fengniao dimension table does not know %s: %v", direction.version, err))
			recorder.Uncertain(StageEquity, UncertainExecutionFailed, "equity expansion did not run: the fengniao dimension table does not know %s (%v)", direction.version, err)
			return subjects, []EquityLink{}, false
		}
		dimensions[direction.version] = dimension
	}
	walk := &equityWalk{
		service: s, recorder: recorder, budget: budget, tally: &stageTally{},
		limits: limits, dimensions: dimensions, seen: map[string]bool{},
		links: []EquityLink{}, subjects: []SubjectInput{},
	}
	recorder.Open(StageEquity, fmt.Sprintf("resolve brand keywords, then walk %d level(s) of 对外投资 / 股东, at most %d company(ies) in the tree", limits.EquityRounds, limits.MaxEquityCompanies))

	queue := make([]equityNode, 0, limits.MaxEquityCompanies)
	domainOnly := 0
	for index := range subjects {
		subject := subjects[index]
		if subject.Status != SubjectReady {
			// 只有品牌简称的种子在这里定主体：模糊搜索是唯一能把它变成完整企业名的一步，
			// 而完整企业名才是 ICP 与股权穿透都认的东西。定不下来就原样留着。
			if subject.Source != SourceCallerKeyword {
				continue
			}
			resolved, node, ok := walk.resolveKeywordSubject(ctx, subject)
			if !ok {
				continue
			}
			subjects[index] = resolved
			if walk.accept(resolved.UnitName) {
				queue = append(queue, node)
			}
			continue
		}
		if subject.UnitName == "" {
			// 只有域名的种子：上游只按企业名查，域名进不去这棵树。
			domainOnly++
			continue
		}
		if walk.accept(subject.UnitName) {
			queue = append(queue, equityNode{name: subject.UnitName, level: 1})
		}
	}

	for index := 0; index < len(queue); index++ {
		if walk.stopped {
			walk.incomplete = true
			kind := walk.stopKind
			if kind == "" {
				kind = UncertainQuotaExhausted
			}
			reason := walk.stopReason
			if reason == "" {
				reason = "after a credential or quota failure"
			}
			recorder.Uncertain(StageEquity, kind, "the equity walk stopped at %q %s: %d company(ies) that were already in the tree were not expanded, so their parents and subsidiaries are unknown", queue[index].name, reason, len(queue)-index)
			break
		}
		node := queue[index]
		entid := node.entid
		if entid == "" {
			// 行里给的 entid 一律不采信：名字字段与 entid 的对应关系在 B2/B4 上没有实测
			// 证据，所以下一层用完整企业名重新定一次主体，多花一次搜索换一次确认。
			candidate, ok := walk.lookup(ctx, node.name, true)
			if !ok {
				continue
			}
			entid = candidate.EntID
		}
		queue = append(queue, walk.expand(ctx, node, entid)...)
	}

	if walk.capped > 0 {
		walk.incomplete = true
		recorder.Uncertain(StageEquity, UncertainBudgetExhausted, "the equity tree is capped at %d company(ies): %d row(s) were recorded as relationships but not taken on as seeds, so their own parents and subsidiaries were not looked up", limits.MaxEquityCompanies, walk.capped)
	}
	if walk.notOrganisation > 0 {
		recorder.Note(StageEquity, "%d row(s) named something that does not look like a registered organisation (no 公司/企业/集团/中心/事务所/大学/银行/Ltd/Limited/… in the name): they are recorded as relationships, but they are not queried as companies — natural persons are common in 股东 rows", walk.notOrganisation)
	}
	if walk.depthSkipped > 0 {
		recorder.Note(StageEquity, "%d company(ies) at level %d were recorded but not expanded: the walk stops after %d level(s) of 对外投资 / 股东, and equity_rounds is the knob that deepens it", walk.depthSkipped, limits.EquityRounds+1, limits.EquityRounds)
	}
	if domainOnly > 0 {
		recorder.Note(StageEquity, "%d seed(s) carry only a root domain: the company data channel is queried by company name, so a domain cannot be looked up in it", domainOnly)
	}
	if len(walk.subjects) > 0 {
		recorder.Note(StageEquity, "%d company(ies) were added as seeds from the equity tree: their names are as the upstream rows recorded them, and each one goes through the later stages like any other seed", len(walk.subjects))
	}
	// 接纳的公司按发现顺序加成种子：它们和调用方给的种子走同一条路，来源、关系与
	// 持股比例原值都跟着，便于调用方回头核对每一条是从哪来的。
	added := make([]Subject, 0, len(walk.subjects))
	for _, input := range walk.subjects {
		added = append(added, Subject{SubjectInput: input, Index: len(subjects) + len(added), Status: SubjectReady})
	}
	status := walk.tally.status()
	if walk.incomplete && status == StageCompleted {
		// 知道还有没拿到的部分时，这个阶段不能说"完成了"。
		status = StagePartial
	}
	recorder.Close(StageEquity, status, fmt.Sprintf("%d relationship(s) over %d company(ies), %d added as seed(s)", len(walk.links), walk.companies, len(added)))
	return append(subjects, added...), walk.links, walk.incomplete
}

// accept 把一家公司收进树。返回 false 表示树已经满了：这家公司不会被加成种子，它的
// 维度也不会被查。种子与穿透发现的公司共用这一道上限，所以"树里有多少家"始终是同一个数。
func (w *equityWalk) accept(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || w.seen[name] {
		return false
	}
	if w.companies >= w.limits.MaxEquityCompanies {
		w.capped++
		return false
	}
	w.seen[name] = true
	w.companies++
	return true
}

// resolveKeywordSubject 把"只有品牌简称"的种子换成上游确认过的完整企业名。候选不唯一、
// 没有一家与简称一字不差、或请求本身没发出去时，种子原样保留（仍是 needs_resolution）
// 并已记过不确定项——那不是"没有备案"。
func (w *equityWalk) resolveKeywordSubject(ctx context.Context, subject Subject) (Subject, equityNode, bool) {
	keyword := subject.Key()
	candidate, ok := w.lookup(ctx, keyword, false)
	if !ok {
		return subject, equityNode{}, false
	}
	resolved := subject
	resolved.UnitName = candidate.Name
	resolved.Status = SubjectReady
	resolved.Reason = fmt.Sprintf("resolved from the brand keyword %q by the company data channel: the ICP upstream matches character-exactly, so the short name on its own could not be queried", keyword)
	return resolved, equityNode{name: candidate.Name, entid: candidate.EntID, level: 1}, true
}

// lookup 用一次模糊搜索定主体。exact 为 true 时只认名字一字不差的候选：调用方给的是
// "已确认完整单位名"，上游的近似命中不该替它改写主体；为 false 时用风鸟那套规则（候选
// 唯一，或有一家与关键词一字不差）——品牌简称本来就只是提示，唯一候选是它能给的最强答案。
// 返回 ok=false 时已经记过不确定项。
func (w *equityWalk) lookup(ctx context.Context, keyword string, exact bool) (fengniao.Candidate, bool) {
	if err := w.request(ctx); err != nil {
		w.tally.failed++
		w.markStoppedFromRequest(ctx, err)
		w.recorder.Uncertain(StageEquity, UncertainExecutionFailed, "the company search for %q was not sent: %v. Its parents and subsidiaries are unknown", keyword, err)
		return fengniao.Candidate{}, false
	}
	result, err := w.service.company.Search(ctx, keyword)
	if err != nil {
		outcome := fengniao.OutcomeOf(err)
		w.tally.failed++
		if equityStopsOn(outcome) {
			w.markStoppedFromOutcome(outcome)
		}
		w.recorder.Add(Evidence{Stage: StageEquity, Kind: KindEquityLink, Source: SourceFengniao, Query: keyword, Outcome: string(fengniao.OutcomeOf(err)), Detail: err.Error()})
		w.recorder.Uncertain(StageEquity, UncertainExecutionFailed, "the company search for %q failed: %v. Its parents and subsidiaries are unknown", keyword, err)
		return fengniao.Candidate{}, false
	}
	chosen := equityCandidate(result.Candidates, keyword, exact)
	w.recorder.Add(Evidence{
		Stage: StageEquity, Kind: KindEquityLink, Source: SourceFengniao, Query: keyword,
		Outcome: string(result.Outcome), Count: len(result.Candidates),
		Detail: equitySearchDetail(result.Candidates, chosen, keyword, exact),
	})
	switch result.Outcome {
	case fengniao.OutcomeOK:
	case fengniao.OutcomeNoMatch:
		w.tally.failed++
		w.recorder.Uncertain(StageEquity, UncertainUnverifiedEmpty, "the company search for %q matched nothing: the company data channel has no such name, so no parent or subsidiary could be attributed to it. This is not an empty filing result", keyword)
		return fengniao.Candidate{}, false
	default:
		w.tally.failed++
		w.recorder.Uncertain(StageEquity, UncertainExecutionFailed, "the company search for %q ended as %s: the subject was not resolved, and this is not an empty result", keyword, result.Outcome)
		return fengniao.Candidate{}, false
	}
	if chosen == nil {
		w.tally.failed++
		w.recorder.Uncertain(StageEquity, UncertainOther, "%s", equityAmbiguity(result.Candidates, keyword, exact))
		return fengniao.Candidate{}, false
	}
	w.tally.ok++
	return *chosen, true
}

func (w *equityWalk) markStoppedFromRequest(ctx context.Context, err error) {
	w.stopped = true
	switch {
	case w.budget.Expired(w.service.now()):
		w.stopKind = UncertainDeadlineReached
		w.stopReason = "because the run deadline was reached"
	case ctx.Err() != nil:
		w.stopKind = UncertainExecutionFailed
		w.stopReason = fmt.Sprintf("because execution stopped (%v)", err)
	default:
		w.stopKind = UncertainBudgetExhausted
		w.stopReason = fmt.Sprintf("because the request budget was exhausted (%v)", err)
	}
}

func (w *equityWalk) markStoppedFromOutcome(outcome fengniao.Outcome) {
	w.stopped = true
	switch outcome {
	case fengniao.OutcomeAuthError:
		w.stopKind = UncertainInvalidCredential
		w.stopReason = "after a credential or quota failure"
	case fengniao.OutcomeCanceled:
		w.stopKind = UncertainExecutionFailed
		w.stopReason = "because execution was canceled"
	default:
		w.stopKind = UncertainQuotaExhausted
		w.stopReason = "after a credential or quota failure"
	}
}

// request 记一次上游请求的账：取消、运行期限、HTTP 预算都先过一遍，通过了才真的发。
func (w *equityWalk) request(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.budget.Expired(w.service.now()) {
		w.budget.DeadlineExceeded(StageEquity)
		return fmt.Errorf("the run deadline was reached")
	}
	return w.budget.Take(BudgetHTTPRequests, 1, StageEquity)
}

// expand 读一家公司两个方向的数据，返回下一层要展开的公司。
func (w *equityWalk) expand(ctx context.Context, node equityNode, entid string) []equityNode {
	next := make([]equityNode, 0, 4)
	for _, direction := range equityDirections {
		if w.stopped {
			return next
		}
		next = append(next, w.walkDirection(ctx, node, entid, direction)...)
	}
	return next
}

// walkDirection 读一个方向的一个维度：一次调用、一行一条关系。返回下一层要展开的公司，
// 只包括这一层新接纳、而且还没到配置深度的那些。
func (w *equityWalk) walkDirection(ctx context.Context, node equityNode, entid string, direction equityDirection) []equityNode {
	dimension := w.dimensions[direction.version]
	if err := w.request(ctx); err != nil {
		w.tally.failed++
		w.markStoppedFromRequest(ctx, err)
		w.recorder.Uncertain(StageEquity, UncertainExecutionFailed, "the %s of %q were not queried: %v. They are unknown rather than absent", direction.summary, node.name, err)
		return nil
	}
	result, err := w.service.company.Fetch(ctx, entid, dimension)
	if err != nil {
		outcome := fengniao.OutcomeOf(err)
		w.tally.failed++
		if equityStopsOn(outcome) {
			w.markStoppedFromOutcome(outcome)
		}
		w.recorder.Add(Evidence{Stage: StageEquity, Kind: KindEquityLink, Source: SourceFengniao, Query: node.name, Outcome: string(outcome), Detail: err.Error()})
		w.recorder.Uncertain(StageEquity, UncertainExecutionFailed, "the %s of %q failed: %v. They are unknown rather than absent", direction.summary, node.name, err)
		return nil
	}
	w.recorder.Add(Evidence{
		Stage: StageEquity, Kind: KindEquityLink, Source: SourceFengniao, Query: node.name,
		Outcome: string(result.Outcome), Count: result.RecordCount,
		Detail: fmt.Sprintf("%s %s for %s, entid %s, upstream total %d", result.DimensionLabel, direction.version, node.name, entid, result.UpstreamTotal),
	})
	switch result.Outcome {
	case fengniao.OutcomeOK:
	case fengniao.OutcomeEmpty:
		// 上游明确回了"这一维度没有记录"：这是答案，不是失败。
		w.tally.ok++
		return nil
	default:
		w.tally.failed++
		w.recorder.Uncertain(StageEquity, UncertainExecutionFailed, "the %s query for %q ended as %s: they are unknown rather than absent", direction.summary, node.name, result.Outcome)
		return nil
	}
	w.tally.ok++
	if result.RecordsTruncated {
		// 一个维度单次最多回 5 条，分页参数无效：列表本身被截断时，这棵树只能说是一个抽样。
		w.incomplete = true
		w.recorder.Uncertain(StageEquity, UncertainSampling, "%s of %q returned %d of the %d record(s) the upstream reports: one query reads at most %d record(s) of a dimension, so the rest of that list is unknown", direction.summary, node.name, result.RecordCount, result.UpstreamTotal, fengniao.MaxRecordsPerDimension)
	}

	next := make([]equityNode, 0, len(result.Records))
	unreadable := 0
	var observedKeys []string
	for _, record := range result.Records {
		other, ok := rowCompanyName(record, direction)
		if !ok {
			unreadable++
			if observedKeys == nil {
				observedKeys = recordKeys(record)
			}
			continue
		}
		link, added := w.record(node, other, rowValue(record, direction.stakeField), direction)
		w.links = append(w.links, link)
		if !added {
			continue
		}
		discovered := equityNode{name: link.Company, level: link.Level}
		if discovered.level <= w.limits.EquityRounds {
			next = append(next, discovered)
		} else {
			w.depthSkipped++
		}
	}
	if unreadable > 0 {
		// 上游报了这一行、我们却读不出公司名：丢掉的是关系，不是"这里没有关系"。
		w.incomplete = true
		w.unreadable += unreadable
		w.recorder.Uncertain(StageEquity, UncertainOther, "%d of the %d %s row(s) for %q carried no field this package recognises as a company name (row fields: %s): those companies are unknown rather than absent", unreadable, result.RecordCount, direction.summary, node.name, strings.Join(observedKeys, ", "))
	}
	return next
}

// record 把一条上游行记成一条关系，并决定那家公司要不要进树。other 是新发现的公司名，
// node 是正在展开的那一家；方向决定谁写在母的一边。关系一定产出（它是上游给的事实），
// added 为 false 表示这家公司没进树：名字已经在树里、名字不像企业形态，或树已经满了。
func (w *equityWalk) record(node equityNode, other string, stake string, direction equityDirection) (EquityLink, bool) {
	parent, child := node.name, other
	if !direction.downward {
		parent, child = other, node.name
	}
	link := EquityLink{
		Level: node.level + 1, Parent: parent, Child: child, Company: other,
		Relation: direction.relation, SourceRef: direction.version,
		Stake: stake, Source: SourceFengniao,
	}
	switch {
	case w.seen[other]:
		// 已经在树里（种子，或更早那一层已经发现过）：这条边照样记，但不重复接纳。
	case !looksLikeOrganisation(other):
		w.notOrganisation++
	case w.accept(other):
		link.SubjectAdded = true
		providedAt := w.service.now()
		w.subjects = append(w.subjects, SubjectInput{
			UnitName: other, Relation: direction.relation, Stake: stake,
			Source:     SourceFengniao,
			SourceRef:  fmt.Sprintf("fengniao %s (%s) of %s", direction.relation, direction.version, node.name),
			ProvidedAt: &providedAt,
		})
		return link, true
	}
	return link, false
}

// rowCompanyName 从上游一行里取公司名，按这个维度给出的候选字段依次试。取不到返回
// false：调用方把这一行记成"读不出来"，而不是当成"没有这家公司"。
func rowCompanyName(record map[string]interface{}, direction equityDirection) (string, bool) {
	for _, field := range direction.nameFields {
		if name := rowValue(record, field); name != "" {
			return name, true
		}
	}
	return "", false
}

// rowValue 取一个字段的字符串值。上游的比例有时是字符串、有时是数字，所以两种都认；
// 其余类型一律当没给，不在这里替上游做类型转换。
func rowValue(record map[string]interface{}, field string) string {
	switch typed := record[field].(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strings.TrimSpace(fmt.Sprintf("%v", typed))
	default:
		return ""
	}
}

// recordKeys 给出一行里真实存在的字段名，按字母序。只报字段名、不报取值：这一句是给
// "上游换了字段名"这种情况用的，不需要把数据抄进证据。
func recordKeys(record map[string]interface{}) []string {
	keys := make([]string, 0, len(record))
	for key := range record {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// orgMarkers 是判断名字像不像登记过的企业用的标记。上游的股东行里没有"这是自然人还是
// 企业"的类型字段，所以只能看名字形态——这是一条启发式规则，宁可漏掉几个不按常规命名的
// 组织（它们仍然记在关系里，只是不查），也不要把人名当企业去查备案：那只会白花额度，
// 再换回一个分不清"确实没有备案"还是"被限流"的空结果。
var orgMarkers = []string{
	"公司", "企业", "集团", "中心", "事务所", "研究院", "研究所", "委员会", "协会", "学会", "基金会",
	"学校", "学院", "大学", "医院", "银行", "工厂", "厂", "店", "合作社", "合伙", "工作室",
	"LTD", "LIMITED", "INC", "CORP", "CO.", "COMPANY", "GROUP", "HOLDING", "LLC", "GMBH", "PTE", "S.A.",
}

// looksLikeOrganisation 判断一个名字像不像登记过的企业：名字里含任一个企业形态标记就算。
func looksLikeOrganisation(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	upper := strings.ToUpper(trimmed)
	for _, marker := range orgMarkers {
		if strings.Contains(trimmed, marker) || strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

// equityCandidate 在候选里挑出可以直接用的那一家，挑不出来返回 nil。命中类型不是"公司
// 名称"的先剔掉：那说明关键词落在候选的关联字段上（股东、企业别名之类），那家候选不是
// 我们要的主体。exact 为 true 时只认名字一字不差的候选。
func equityCandidate(candidates []fengniao.Candidate, keyword string, exact bool) *fengniao.Candidate {
	usable := make([]fengniao.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.MatchType != "" && candidate.MatchType != matchTypeCompanyName {
			continue
		}
		usable = append(usable, candidate)
	}
	if exact {
		for index := range usable {
			if strings.TrimSpace(usable[index].Name) == strings.TrimSpace(keyword) {
				return &usable[index]
			}
		}
		return nil
	}
	return fengniao.ChooseCandidate(usable, keyword)
}

// equitySearchDetail 给人读的搜索说明：回了几家候选、采信的是哪一家、为什么。exact 为
// true 时说明这次只认一字不差的名字，这样"为什么没采信上游给的近似候选"在证据里读得出来。
func equitySearchDetail(candidates []fengniao.Candidate, chosen *fengniao.Candidate, keyword string, exact bool) string {
	detail := fmt.Sprintf("company search, %d candidate(s)", len(candidates))
	if exact {
		detail += ", exact name match required"
	}
	switch {
	case chosen == nil:
		detail += ", no candidate accepted"
	case strings.TrimSpace(chosen.Name) == strings.TrimSpace(keyword):
		detail += fmt.Sprintf(", matched by exact name: %s (entid %s)", chosen.Name, chosen.EntID)
	default:
		detail += fmt.Sprintf(", the only candidate: %s (entid %s)", chosen.Name, chosen.EntID)
	}
	return detail
}

// equityAmbiguity 说明为什么没有替调用方定主体，并把候选名字列出来：调用方拿完整单位名
// 重试就能成功，所以这份候选是这次调用最有用的产出。方括号里是上游给的命中字段，说明
// 那家候选不是靠公司名命中的。
func equityAmbiguity(candidates []fengniao.Candidate, keyword string, exact bool) string {
	names := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		name := strings.TrimSpace(candidate.Name)
		if name == "" {
			name = "(candidate without a name)"
		}
		if candidate.MatchType != "" && candidate.MatchType != matchTypeCompanyName {
			name += " [" + candidate.MatchType + "]"
		}
		names = append(names, name)
	}
	shown := names
	if len(shown) > maxEquityCandidateNames {
		shown = shown[:maxEquityCandidateNames]
	}
	joined := strings.Join(shown, " / ")
	if len(names) > len(shown) {
		joined += " / …"
	}
	rule := "no candidate carries exactly that name"
	if exact {
		rule = "the caller gave a complete registered company name, so only an exact match is accepted"
	}
	return fmt.Sprintf("the company search for %q did not settle on one subject: %d candidate(s) (%s), and %s. Pass a complete registered company name instead: guessing the subject from a short name is the easiest way to attribute another company's filings to this one", keyword, len(names), joined, rule)
}

// equityStopsOn 决定一类失败要不要停下整条穿透链。凭据被拒、额度用尽、调用方取消这三种
// 对后面每一次调用都是同样的结果，继续问只是把同一笔账再花一遍；其余失败（限流、超时、
// 上游故障）按公司分别记账，能走多远走多远。
func equityStopsOn(outcome fengniao.Outcome) bool {
	switch outcome {
	case fengniao.OutcomeAuthError, fengniao.OutcomeQuotaExhausted, fengniao.OutcomeCanceled:
		return true
	default:
		return false
	}
}
