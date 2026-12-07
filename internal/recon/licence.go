package recon

import (
	"context"
	"fmt"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/icp"
)

// 备案号递归。ICP 备案号分两段：单位级的「青ICP备05001236号」与服务级的
// 「青ICP备05001236号-2」。上游按字符精确匹配，所以拿单位名或单位级号码查不出这家
// 单位名下的其它网站，只有把服务序号逐个试过去才能把它们捞出来。参考实现
// （自动化信息收集Skills 的模式 2）正是用 青ICP备05001236号-2/-3/-4 反查出
// ljxsdz.com 与它当时的地址；这里做的是同一件事，只是把"试几个"变成了有上限、
// 有节流、有记账、失败如实上报的一步。
//
// 三处不能想当然：
//
//   - 基号从哪来。实测（docs/archive/VERIFICATION_20260918.md）web 类型返回的是 mainLicence
//     （单位级）与 serviceLicence（服务级），licence 字段在任何类型上都没被观测到，
//     所以基号优先取 mainLicence，其次才从 serviceLicence 上切服务序号。
//   - 只切末尾那一段小数字。B2 类经营许可证的号码里也带八位数字段
//     （粤B2-20090059-5），按最后一段横线切会把 粤B2-20090059 切成 粤B2。
//   - 一次探测只读一页。一个服务级号码下可能挂着很多网站，探测只读第一页，
//     "上游报的总数比回来的一页多"时必须说出来，不能当成"就这些"。

// maxLicenceServiceDigits 是服务序号的位数上限。服务序号是个小数字，而号码自身的
// 数字段是八位（00000000 / 20090059），用位数把这两者分开。
const maxLicenceServiceDigits = 3

// licenceBase 从一个备案号里切出可递归的基号；认不出来的号码返回 ok=false。
// 宁可少试，也不要把一个看不懂的字符串变出 -1 … -N 去问上游。
func licenceBase(licence string) (string, bool) {
	trimmed := strings.TrimSpace(licence)
	if !looksLikeFilingLicence(trimmed) {
		return "", false
	}
	index := strings.LastIndex(trimmed, "-")
	if index < 0 {
		return trimmed, true
	}
	service := trimmed[index+1:]
	if strings.Trim(service, "0123456789") != "" {
		// 横线后面不是数字：这不是"基号-服务序号"的形态。
		return "", false
	}
	if len(service) > maxLicenceServiceDigits {
		// 这一段数字太长，是号码自身的数字段，不是服务序号。
		return trimmed, true
	}
	return trimmed[:index], true
}

// looksLikeFilingLicence 只认观测过的两种形态：ICP 备案号（含 ICP备 / ICP证）与
// 省简称 + B1/B2 的增值电信业务经营许可证号。
func looksLikeFilingLicence(licence string) bool {
	if licence == "" {
		return false
	}
	upper := strings.ToUpper(licence)
	return strings.Contains(upper, "ICP") || strings.Contains(upper, "B1-") || strings.Contains(upper, "B2-")
}

// licenceProbes 是一次运行里备案号递归的账本：见过的号码（探过或上游返回过，都不再
// 花第二次请求）、待展开的基号、调用方直接带来的号码，以及已经发出多少次探测。
type licenceProbes struct {
	seen      map[string]bool
	bases     *orderedSet
	requested *orderedSet
	probes    int
	found     int
	recorder  *Recorder
	budget    *Budget
	rhythm    *throttle
	tally     *stageTally
	domains   *orderedSet
	limits    Limits
}

func newLicenceProbes(recorder *Recorder, budget *Budget, rhythm *throttle, tally *stageTally, domains *orderedSet, limits Limits) *licenceProbes {
	return &licenceProbes{
		seen:      map[string]bool{},
		bases:     newOrderedSet(),
		requested: newOrderedSet(),
		recorder:  recorder,
		budget:    budget,
		rhythm:    rhythm,
		tally:     tally,
		domains:   domains,
		limits:    limits,
	}
}

// observeLicences 记下一页响应里出现过的备案号：见过的号码不再探第二次，能切出基号的
// 进待展开队列。
func (p *licenceProbes) observeLicences(licences []string) {
	for _, licence := range licences {
		trimmed := strings.TrimSpace(licence)
		if trimmed == "" || p.seen[trimmed] {
			continue
		}
		p.seen[trimmed] = true
		if base, ok := licenceBase(trimmed); ok {
			p.bases.add(base)
		}
	}
}

// request 记下调用方带来的备案号：它还没有被上游返回过，所以要先探它自己一次；基号也
// 一并展开，因为同一个号下的其它服务序号才是递归要捞的东西。返回它是不是能查的备案号。
func (p *licenceProbes) request(licence string) bool {
	trimmed := strings.TrimSpace(licence)
	base, ok := licenceBase(trimmed)
	if !ok {
		return false
	}
	p.requested.add(trimmed)
	p.bases.add(base)
	return true
}

// harvest 把探测到的域名并进阶段共享的集合。候选上限先到时停下：拿不到的就是未知，
// 不是"没有"。
func (p *licenceProbes) harvest(domains []string) bool {
	for _, domain := range domains {
		if p.domains.seen[domain] {
			continue
		}
		if err := p.budget.Take(BudgetCandidates, 1, StageICP); err != nil {
			p.recorder.Uncertain(StageICP, UncertainExecutionFailed, "candidate domains from licence recursion stopped at %q: %v", domain, err)
			return true
		}
		p.domains.add(domain)
		p.found++
	}
	return false
}

// probeLicences 按基号递归探测，把探到的域名并进阶段共享的域名集合。返回 true 表示
// 知道还有没探完的号码（探测上限或一页读不完）：阶段因此不能说"完成"。
func (s *Service) probeLicences(ctx context.Context, p *licenceProbes, subject Subject) bool {
	// 待探队列：调用方带来的号码排最前面（它们的记录还没有），随后按基号展开成
	// 「基号本身 + -1 … -N」。基号本身也要试：上游里确实存在只有基号的记录，而且
	// "返回过 -5 却没返回 -1"是常见情况，不能假设 -1 就是主站。
	queue := newOrderedSet()
	for _, licence := range p.requested.items {
		queue.add(licence)
	}
	expanded := 0
	incomplete := false
	// expand 把待展开的基号摊成「基号本身 + -1 … -N」填进队列。它必须在进循环之前先跑
	// 一次，并在每次探到新基号之后再跑一次：队列为空时 for 的条件第一次就不成立，把展开
	// 留在循环体里只会得到"没有请求就不展开、不展开就没有请求"。
	expand := func() {
		for ; expanded < len(p.bases.items); expanded++ {
			base := p.bases.items[expanded]
			queue.add(base)
			for number := 1; number <= p.limits.ICPLicenceVariants; number++ {
				queue.add(fmt.Sprintf("%s-%d", base, number))
			}
		}
	}
	expand()
	for index := 0; index < len(queue.items); index++ {
		licence := queue.items[index]
		if p.seen[licence] {
			continue
		}
		if p.probes >= p.limits.ICPLicenceProbes {
			p.recorder.Uncertain(StageICP, UncertainBudgetExhausted, "licence recursion for %s stopped at the probe limit of %d: %d queued licence number(s) were not probed, so the sites filed under them are unknown rather than absent", subject.Key(), p.limits.ICPLicenceProbes, len(queue.items)-index)
			return true
		}
		// 记账在真发请求之前：取消、期限、HTTP 预算与节流都先过一遍，和翻页那条路一样。
		if err := ctx.Err(); err != nil {
			p.recorder.Uncertain(StageICP, UncertainExecutionFailed, "licence recursion for %s stopped before probing %s: %v. The sites filed under that number are unknown", subject.Key(), licence, err)
			p.tally.failed++
			break
		}
		if p.budget.Expired(s.now()) {
			p.budget.DeadlineExceeded(StageICP)
			p.recorder.Uncertain(StageICP, UncertainDeadlineReached, "licence recursion for %s stopped before probing %s: the run deadline was reached", subject.Key(), licence)
			p.tally.failed++
			break
		}
		if err := p.budget.Take(BudgetHTTPRequests, 1, StageICP); err != nil {
			p.recorder.Uncertain(StageICP, UncertainExecutionFailed, "licence recursion for %s stopped before probing %s: %v", subject.Key(), licence, err)
			p.tally.failed++
			break
		}
		if err := p.rhythm.Wait(ctx); err != nil {
			p.recorder.Uncertain(StageICP, UncertainExecutionFailed, "licence recursion for %s stopped before probing %s: %v", subject.Key(), licence, err)
			p.tally.failed++
			break
		}
		p.probes++
		p.seen[licence] = true
		result, err := s.icp.Search(ctx, licence, []string{"web"}, 1, p.limits.ICPPageSize)
		if err != nil {
			p.recorder.Add(Evidence{Stage: StageICP, Kind: KindICPFiling, Source: SourceICP, Query: licence, Outcome: "error", Detail: err.Error()})
			p.recorder.Uncertain(StageICP, UncertainExecutionFailed, "licence probe %s failed: %v. The sites filed under it are unknown", licence, err)
			p.tally.failed++
			break
		}
		filing := icpPageOutcome(result)
		p.recorder.Add(Evidence{
			Stage: StageICP, Kind: KindICPFiling, Source: SourceICP, Query: licence,
			Outcome: filing.outcome, Count: len(filing.domains),
			Detail: licenceProbeDetail(filing, licence),
		})
		if filing.outcome != string(icp.OutcomeOK) {
			p.tally.failed++
			p.recorder.Uncertain(StageICP, icpUncertaintyKind(filing.outcome), "%s", licenceProbeFailure(filing.outcome, licence))
			if filing.outcome == string(icp.OutcomeRateLimited) {
				p.rhythm.Penalize()
			}
			break
		}
		p.tally.ok++
		p.rhythm.Relax()
		p.observeLicences(filing.licences)
		// 这一页可能带出新的基号：先摊进队列，外层循环的下一次判断才看得见它们。
		expand()
		if p.harvest(filing.domains) {
			p.tally.failed++
			break
		}
		if filing.total > len(filing.domains) {
			incomplete = true
			p.recorder.Uncertain(StageICP, UncertainSampling, "licence probe %s read %d of the %d record(s) the upstream reports for it: one probe reads one page of one licence number, so the remaining sites filed under it are unknown", licence, len(filing.domains), filing.total)
		}
	}
	return incomplete
}

// licenceProbeDetail 给一次探测写说明：读的是哪个号码、上游报了多少条、这些站点登记在
// 哪家单位名下。
func licenceProbeDetail(filing icpPageResult, licence string) string {
	detail := fmt.Sprintf("licence probe %s, page 1, upstream total %d", licence, filing.total)
	if len(filing.unitNames) > 0 {
		names := filing.unitNames
		if len(names) > 2 {
			names = append(append([]string(nil), names[:2]...), "…")
		}
		detail += ", filed by " + strings.Join(names, " / ")
	}
	return detail
}

// licenceProbeFailure 把探测的失败结局翻成"这不是空结果"的说法。翻页那条路已经有一套
// 同口径的文案，这里按同样的意思写，因为两种失败对调用方意味着同一件事。
func licenceProbeFailure(outcome, licence string) string {
	switch outcome {
	case string(icp.OutcomeEmptyUnverified):
		return fmt.Sprintf("licence probe %s came back as an unverified empty list: the upstream returns 200 with zero rows both for a real no-match and when it silently suppresses a request, so neither 'this licence number has no other site' nor 'the remaining numbers were probed' can be claimed", licence)
	case string(icp.OutcomeRateLimited):
		return fmt.Sprintf("ICP is rate limiting the licence probe %s: this number was not answered, and the interval was raised. Not an empty result", licence)
	case string(icp.OutcomeTimeout):
		return fmt.Sprintf("licence probe %s timed out: the sites filed under it are unknown", licence)
	default:
		return fmt.Sprintf("licence probe %s ended as %s: the sites filed under it are unknown", licence, outcome)
	}
}
