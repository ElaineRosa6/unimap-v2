package recon

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/icp"
)

// DefaultEnginePageSize 是引擎阶段每台引擎每次取多少条的默认值。它按"够看清结构、
// 不至于把一次试运行变成一次搬运"取小值；翻页与更大规模要等真实计量之后再调。
// 运行期的生效值在 Limits.EnginePageSize 上（配置 engine_page_size 可以改）。
const DefaultEnginePageSize = 20

// stageTally 把"这个阶段成了几次、败了几次"翻成阶段状态。跳过与失败必须能分开：
// 没配置（skipped）和配了但没答上来（failed）的补救动作完全不同。
type stageTally struct {
	ok     int
	failed int
}

func (t *stageTally) status() StageStatus {
	switch {
	case t.ok == 0 && t.failed == 0:
		return StageSkipped
	case t.failed == 0:
		return StageCompleted
	case t.ok == 0:
		return StageFailed
	default:
		return StagePartial
	}
}

// orderedSet 是保持插入顺序的去重集合：输出顺序稳定，两次运行才能逐条比对。
type orderedSet struct {
	items []string
	seen  map[string]bool
}

func newOrderedSet() *orderedSet {
	return &orderedSet{seen: make(map[string]bool)}
}

func (s *orderedSet) add(value string) bool {
	if value == "" || s.seen[value] {
		return false
	}
	s.seen[value] = true
	s.items = append(s.items, value)
	return true
}

// seedRootDomains 把调用方直接给出的根域名放进域名列表：它们是已确认输入，不需要
// 上游确认，所以不消耗 HTTP 预算，只算候选数。
func seedRootDomains(budget *Budget, recorder *Recorder, subjects []Subject) []string {
	set := newOrderedSet()
	for _, subject := range subjects {
		if subject.Status != SubjectReady || subject.RootDomain == "" || set.seen[subject.RootDomain] {
			continue
		}
		if err := budget.Take(BudgetCandidates, 1, StageInput); err != nil {
			recorder.Uncertain(StageInput, UncertainOther, "root domain %q was dropped: %v", subject.RootDomain, err)
			continue
		}
		set.add(subject.RootDomain)
	}
	return set.items
}

// dedupeOrdered 保持首次出现顺序去重，并保证返回非 nil 切片（JSON 契约里是数组，
// 不是 null）。
func dedupeOrdered(values []string) []string {
	set := newOrderedSet()
	for _, value := range values {
		set.add(value)
	}
	if set.items == nil {
		return []string{}
	}
	return set.items
}

// assetSet 是这次运行收集到的资产：按去重键合并，新增一条就申请一次资产预算，
// 超预算时停下并把 truncated 记上。
type assetSet struct {
	list      []Asset
	index     map[string]int
	received  int
	truncated bool
	budget    *Budget
}

func newAssetSet(budget *Budget) *assetSet {
	return &assetSet{list: []Asset{}, index: make(map[string]int), budget: budget}
}

// add 收下一条资产。合并到已有键时不消耗新预算：它没有增加结果集的大小。
func (a *assetSet) add(asset Asset, stage StageName) {
	a.received++
	if asset.Key == "" {
		asset.Key = assetKey(asset)
	}
	if len(asset.Sources) == 0 && asset.Source != "" {
		asset.Sources = []string{asset.Source}
	}
	if idx, exists := a.index[asset.Key]; exists {
		mergeAssetInto(&a.list[idx], asset)
		return
	}
	if a.budget != nil {
		if err := a.budget.Take(BudgetAssets, 1, stage); err != nil {
			a.truncated = true
			return
		}
	}
	if asset.Sources == nil {
		asset.Sources = []string{}
	}
	a.index[asset.Key] = len(a.list)
	a.list = append(a.list, asset)
}

// runEngines 用根域名查测绘引擎。每台引擎每条查询只取一页；预算用尽就停下并如实
// 上报截断，不悄悄把上限放大。
//
// allowedEngines 把候选引擎收窄到本部署真正启用的那些：请求里点名一台没启用的
// 引擎，等到的只会是"适配器不存在"，不如在本地就说明白。
func (s *Service) allowedEngines(engines []string) []string {
	if s.engineNames == nil {
		return engines
	}
	allowed := make(map[string]bool, len(s.engineNames))
	for _, name := range s.engineNames {
		allowed[strings.ToLower(strings.TrimSpace(name))] = true
	}
	filtered := make([]string, 0, len(engines))
	for _, engine := range engines {
		if allowed[engine] {
			filtered = append(filtered, engine)
		}
	}
	return filtered
}

// engineTarget 是一次引擎查询的对象：一个根域名或一个单位名。两种都走同一套预算、
// 证据与入库逻辑，只有生成查询语句的方式不同。
type engineTarget struct {
	Kind  string
	Value string
}

func (t engineTarget) query(engine string) (string, bool) {
	if t.Kind == targetOrg {
		return OrgQuery(engine, t.Value)
	}
	return DomainQuery(engine, t.Value)
}

// targetOrg / targetDomain 是 engineTarget 的两种取值。
const (
	targetOrg    = "org"
	targetDomain = "domain"
)

// engineTargets 排出这次运行要查的对象：先域名，后单位名。顺序固定，证据的次序
// 因此每次都一样。
//
// 单位名只对 Status == SubjectReady 的主体发起。needs_resolution 的主体带的是品牌
// 简称，上游是字符精确匹配，"腾讯"这种简称查不出东西——拿它去查不只是白烧一次
// 搜索，还会把"查过了没有"和"还没到能查的程度"混成一件事。
//
// 同一类同一值只排一次。调用方从名单和 --unit-name 两处给同一个单位名是常事，域名那
// 一路已经在 ICP 阶段去过重，单位名这边不去重就会把同一句查询发两遍：两倍的上游
// 开销、两条一模一样的证据。
func engineTargets(domains []string, subjects []Subject) []engineTarget {
	targets := make([]engineTarget, 0, len(domains)+len(subjects))
	seen := make(map[string]bool, len(domains)+len(subjects))
	add := func(target engineTarget) {
		key := target.Kind + ":" + target.Value
		if seen[key] {
			return
		}
		seen[key] = true
		targets = append(targets, target)
	}
	for _, domain := range domains {
		if trimmed := strings.TrimSpace(domain); trimmed != "" {
			add(engineTarget{Kind: targetDomain, Value: trimmed})
		}
	}
	for _, subject := range subjects {
		if subject.Status != SubjectReady {
			continue
		}
		if name := strings.TrimSpace(subject.UnitName); name != "" {
			add(engineTarget{Kind: targetOrg, Value: name})
		}
	}
	return targets
}

// runEngines 用根域名与单位名查测绘引擎。每台引擎每条查询只取一页；预算用尽就停下并如实
// 上报。
//
// tally 由调用方持有，跨回灌轮次共用：Open/Close 每轮都会各调一次，而 Close 写的汇总
// 只覆盖最后一轮的话，前几轮已经查成功的次数就被吃掉了——一次运行里 engines 阶段
// 只有一份汇报，它说的是整次运行，不是最后一轮。
func (s *Service) runEngines(ctx context.Context, recorder *Recorder, budget *Budget, domains []string, subjects []Subject, req Request, limits Limits, assets *assetSet, tally *stageTally) {
	if s.engines == nil {
		recorder.Close(StageEngines, StageSkipped, "no engine channel is configured")
		return
	}
	engines := QueryEngines(req.Engines)
	engines = s.allowedEngines(engines)
	if len(engines) == 0 {
		recorder.Close(StageEngines, StageSkipped, "none of the requested engines has a query template, or the deployment has none of them enabled")
		return
	}
	targets := engineTargets(domains, subjects)
	if len(targets) == 0 {
		recorder.Close(StageEngines, StageSkipped, "no root domain or unit name reached this stage")
		return
	}
	orgCount := 0
	for _, target := range targets {
		if target.Kind == targetOrg {
			orgCount++
		}
	}
	recorder.Open(StageEngines, fmt.Sprintf("%d domain(s) and %d unit name(s) × %d engine(s), at most %d search(es)", len(targets)-orgCount, orgCount, len(engines), limits.MaxEngineSearches))

	stop := false
	for _, target := range targets {
		for _, engine := range engines {
			if stop {
				break
			}
			if !s.searchOneEngine(ctx, recorder, budget, engine, target, limits, assets, tally) {
				stop = true
			}
		}
	}
	recorder.Close(StageEngines, tally.status(), fmt.Sprintf("%d search(es) answered, %d failed", tally.ok, tally.failed))
}

// searchOneEngine 跑一次"一台引擎 × 一个对象"的查询，把预算扣减、证据记录与资产入库
// 一次走完。返回 false 表示这一阶段该停了：预算或 deadline 用尽，继续查只是把后续
// 每一次都变成必失败。
func (s *Service) searchOneEngine(ctx context.Context, recorder *Recorder, budget *Budget, engine string, target engineTarget, limits Limits, assets *assetSet, tally *stageTally) bool {
	query, ok := target.query(engine)
	if !ok {
		return true
	}
	if err := ctx.Err(); err != nil {
		recorder.Uncertain(StageEngines, UncertainDeadlineReached, "engine queries stopped: %v", err)
		tally.failed++
		return false
	}
	if budget.Expired(s.now()) {
		budget.DeadlineExceeded(StageEngines)
		recorder.Uncertain(StageEngines, UncertainDeadlineReached, "engine queries stopped before %s on %s %q: the run deadline was reached", engine, target.Kind, target.Value)
		tally.failed++
		return false
	}
	if err := budget.Take(BudgetEngineSearches, 1, StageEngines); err != nil {
		recorder.Uncertain(StageEngines, UncertainBudgetExhausted, "engine queries stopped before %s on %s %q: %v", engine, target.Kind, target.Value, err)
		tally.failed++
		return false
	}
	if err := budget.Take(BudgetHTTPRequests, 1, StageEngines); err != nil {
		recorder.Uncertain(StageEngines, UncertainBudgetExhausted, "engine queries stopped before %s on %s %q: %v", engine, target.Kind, target.Value, err)
		tally.failed++
		return false
	}

	result, err := s.engines.Search(ctx, map[string]string{engine: query}, EngineSearchOptions{
		Page:      1,
		PageSize:  limits.EnginePageSize,
		MaxAssets: limits.MaxAssets,
	})
	if err != nil {
		recorder.Add(Evidence{Stage: StageEngines, Kind: KindEngineSearch, Source: engine, Query: query, Outcome: "error", Detail: err.Error()})
		recorder.Uncertain(StageEngines, UncertainExecutionFailed, "engine %s on %s %q failed: %v. What it would have returned is unknown", engine, target.Kind, target.Value, err)
		tally.failed++
		return true
	}
	source := result.Sources[engine]
	outcome := source.Outcome
	if outcome == "" {
		outcome = result.Outcome
	}
	recorder.Add(Evidence{
		Stage: StageEngines, Kind: KindEngineSearch, Source: engine, Query: query,
		Outcome: outcome, Count: source.TotalAssets,
		Detail: engineDetail(source),
	})
	if source.Error != "" {
		// kind 来自引擎适配器自己的凭据结论（invalid_credential / forbidden / …），
		// 不是对文案的二次解析；没有分类可用时才落回执行失败。
		recorder.Uncertain(StageEngines, engineUncertaintyKind(source.ErrorKind), "engine %s answered %s %q with an error: %s. Its coverage here is unknown", engine, target.Kind, target.Value, source.Error)
		tally.failed++
	} else {
		tally.ok++
	}
	for _, asset := range result.Assets {
		if asset.Source == "" {
			asset.Source = engine
		}
		assets.add(asset, StageEngines)
	}
	if assets.truncated {
		recorder.Uncertain(StageEngines, UncertainBudgetExhausted, "asset collection stopped during %s on %s %q: %v", engine, target.Kind, target.Value, ErrBudgetExhausted)
		tally.failed++
		return false
	}
	return true
}

func engineDetail(source EngineSource) string {
	parts := make([]string, 0, 2)
	if source.Engine != "" {
		parts = append(parts, "engine="+source.Engine)
	}
	if source.CredentialID != "" {
		parts = append(parts, "credential="+source.CredentialID)
	}
	if source.Error != "" {
		parts = append(parts, "error="+source.Error)
	}
	return strings.Join(parts, " ")
}

// feedbackRootDomains 从这一轮拿到的资产里取出还没查过的根域名，供下一轮回灌。
//
// 产出上限是真实存在的，这一点要如实说：引擎返回的主机名大多经 NormalizeRootDomain
// 归回已经查过的根域，真正的新域名主要来自跨根的证书/org 命中。所以这一轮是"有上限
// 的扩面"，不是无限递归。
//
// 只取 Host 与 URL：这两个字段是引擎直接给的主机名。IP 不是域名，别从它反推
// ——见 ipShapedRoot。
//
// 同轮内也要去重：两条资产落在同一个新根域上时，只回灌一个种子。外部来源那一块
// 不过 engineTargets 的去重，重复的种子会变成重复的第三方查询。
func feedbackRootDomains(assets []Asset, queried *orderedSet, maxRootDomains int) []string {
	fresh := make([]string, 0, 8)
	seen := make(map[string]bool, 8)
	for _, asset := range assets {
		if len(queried.items)+len(fresh) >= maxRootDomains {
			break
		}
		for _, raw := range []string{asset.Host, asset.URL} {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			root, err := NormalizeRootDomain(raw)
			if err != nil || ipShapedRoot(root) {
				continue
			}
			if queried.seen[root] || seen[root] {
				continue
			}
			seen[root] = true
			fresh = append(fresh, root)
			break
		}
	}
	return fresh
}

// ipShapedRoot 认出"这个根域名其实是一段 IP 的尾巴"。
//
// NormalizeRootDomain 对 IP 没有戒心：它取最后两段，所以 203.0.113.10 归一之后
// 是 113.10，而 https://203.0.113.10:443 这种 Shodan 在只有 IP、没有主机名时拼出来
// 的 URL 也是同一个结果。113.10 查不出任何东西，却会被当成新种子回灌出去，还要占掉
// 一个根域名配额。
//
// 判据是末段全为数字：ICANN 不委派全数字的顶级域，真实根域的末段一定是字母（或
// punycode 的 xn-- 开头），而 IPv4 的末段恰恰总是数字，所以这一条就够，不必在调用
// 方把 scheme 和端口先剥一遍。
func ipShapedRoot(root string) bool {
	labels := strings.Split(root, ".")
	if len(labels) == 0 {
		return false
	}
	last := labels[len(labels)-1]
	if last == "" {
		return false
	}
	for _, r := range last {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// runExternalSources 只跑"配置打开了、而且这次运行显式选了"的第三方来源。
// 两个开关缺一不可：默认不开启向第三方披露种子的任务。
//
// tally 与 runEngines 同理由调用方持有：跨轮共用，阶段汇报说的是整次运行。
func (s *Service) runExternalSources(ctx context.Context, recorder *Recorder, budget *Budget, req Request, domains []string, limits Limits, assets *assetSet, tally *stageTally) {
	if len(s.external) == 0 {
		recorder.Close(StageExternal, StageSkipped, "no external source is configured")
		return
	}
	enabled := make([]ExternalSource, 0, len(s.external))
	for _, source := range s.external {
		if source != nil && source.Enabled() {
			enabled = append(enabled, source)
		}
	}
	if len(enabled) == 0 {
		recorder.Close(StageExternal, StageSkipped, "every configured external source is disabled")
		return
	}
	if len(domains) == 0 {
		recorder.Close(StageExternal, StageSkipped, "no root domain reached this stage")
		return
	}
	if !req.IncludeExternalSources {
		recorder.Close(StageExternal, StageSkipped, "external sources are enabled in the configuration, but this run did not opt in (include_external_sources)")
		recorder.Note(StageExternal, "external sources stay off unless a run explicitly asks for them: they disclose the seed domain to a third party")
		return
	}
	recorder.Open(StageExternal, fmt.Sprintf("%d domain(s) × %d external source(s)", len(domains), len(enabled)))
	for _, source := range enabled {
		recorder.Note(StageExternal, "%s", source.Caveat())
	}
	stop := false
	for _, domain := range domains {
		for _, source := range enabled {
			if stop {
				break
			}
			if err := ctx.Err(); err != nil {
				recorder.Uncertain(StageExternal, UncertainDeadlineReached, "external lookups stopped: %v", err)
				tally.failed++
				stop = true
				break
			}
			if err := budget.Take(BudgetHTTPRequests, 1, StageExternal); err != nil {
				recorder.Uncertain(StageExternal, UncertainBudgetExhausted, "external lookups stopped before %s on %q: %v", source.Name(), domain, err)
				tally.failed++
				stop = true
				break
			}
			names, err := source.Lookup(ctx, domain)
			if err != nil {
				recorder.Add(Evidence{Stage: StageExternal, Kind: KindExternalLookup, Source: source.Name(), Query: domain, Outcome: "error", Detail: err.Error()})
				recorder.Uncertain(StageExternal, UncertainExecutionFailed, "%s lookup for %q failed: %v. Its coverage for this domain is unknown", source.Name(), domain, err)
				tally.failed++
				continue
			}
			sort.Strings(names)
			recorder.Add(Evidence{Stage: StageExternal, Kind: KindExternalLookup, Source: source.Name(), Query: domain, Outcome: "ok", Count: len(names)})
			tally.ok++
			for _, name := range names {
				if err := budget.Take(BudgetCandidates, 1, StageExternal); err != nil {
					recorder.Uncertain(StageExternal, UncertainBudgetExhausted, "candidate names stopped at %q: %v", name, err)
					stop = true
					tally.failed++
					break
				}
				assets.add(Asset{Host: name, Source: source.Name()}, StageExternal)
			}
		}
	}
	recorder.Close(StageExternal, tally.status(), fmt.Sprintf("%d lookup(s) answered, %d failed", tally.ok, tally.failed))
}

// runCorrelate 做本地的关联推断：不发任何请求，每条关系都带置信度与"这不是事实"
// 的说明。
func (s *Service) runCorrelate(recorder *Recorder, budget *Budget, assets *assetSet) ([]Relation, error) {
	recorder.Open(StageCorrelate, "infer shared-attribute relations locally; no request is sent")
	relations, err := Correlate(assets.list, budget, StageCorrelate)
	for _, relation := range relations {
		recorder.Add(Evidence{
			Stage: StageCorrelate, Kind: KindRelationInference, Source: relation.Kind,
			Query: relation.From + " ~ " + relation.To, Outcome: "inferred", Count: 1,
			Detail: fmt.Sprintf("confidence %.2f: %s", relation.Confidence, relation.Basis),
		})
	}
	status := StageCompleted
	if err != nil {
		status = StagePartial
	}
	recorder.Close(StageCorrelate, status, fmt.Sprintf("%d relation(s) inferred from %d asset(s)", len(relations), len(assets.list)))
	return relations, err
}

// outcomeSeverity 用一个稳定次序把多个分组的结局合成一个：限流最重，成功最轻。
// 目的是"只要有一组没答上来，整页就不能当成功"。
func outcomeSeverity(outcome icp.GroupOutcome) int {
	switch outcome {
	case icp.OutcomeOK:
		return 0
	case icp.OutcomeEmptyUnverified:
		return 1
	case icp.OutcomeUpstreamError:
		return 2
	case icp.OutcomeTimeout:
		return 3
	case icp.OutcomeCanceled:
		return 4
	case icp.OutcomeRateLimited:
		return 5
	default:
		return 2
	}
}

// icpPageResult 是一页 ICP 响应的汇总：最坏的结局、从备案记录里提取的根域名、这一页出现过
// 的备案号与单位名，以及上游报的总数。没有域名可提取时返回空切片，Count 由调用方按
// 实际长度记。
//
// 备案号与单位名是给备案号递归用的：递归要知道"哪些号码已经见过"（不必再问一次），
// 也要能在证据里写明探到的域名登记在哪家单位名下。
type icpPageResult struct {
	outcome   string
	domains   []string
	licences  []string
	unitNames []string
	total     int
}

func icpPageOutcome(result *icp.SearchResult) icpPageResult {
	if result == nil {
		return icpPageResult{outcome: string(icp.OutcomeUpstreamError)}
	}
	worst := icp.OutcomeOK
	total := 0
	domains := make([]string, 0, len(result.Groups))
	licences := newOrderedSet()
	unitNames := newOrderedSet()
	for _, group := range result.Groups {
		if outcomeSeverity(group.Outcome) > outcomeSeverity(worst) {
			worst = group.Outcome
		}
		total += group.Total
		for _, record := range group.Results {
			if unitName := strings.TrimSpace(record.UnitName); unitName != "" {
				unitNames.add(unitName)
			}
			// licence 字段在任何类型上都没有被观测到，但上游有这一列，先收着：它不决定
			// "探什么"，只决定"哪些号码不必再探"。
			for _, licence := range []string{record.MainLicence, record.ServiceLicence, record.Licence} {
				if trimmed := strings.TrimSpace(licence); trimmed != "" {
					licences.add(trimmed)
				}
			}
			if strings.TrimSpace(record.Domain) == "" {
				continue
			}
			normalized, err := NormalizeRootDomain(record.Domain)
			if err != nil {
				continue
			}
			domains = append(domains, normalized)
		}
	}
	return icpPageResult{
		outcome:   string(worst),
		domains:   domains,
		licences:  licences.items,
		unitNames: unitNames.items,
		total:     total,
	}
}

// runID 用运行时间给这次扩展一个可引用的标识。
func runID(at time.Time) string {
	return "recon-" + at.UTC().Format("20060102T150405Z")
}
