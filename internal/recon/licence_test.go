package recon

import (
	"context"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- 假上游 -----------------------------------------------------------------

// fakeLicenceICP 按关键词作答。备案号递归要断言的是"这个号码查到了什么"，共享的
// fakeICP 只按页码作答，区分不了关键词。
type fakeLicenceICP struct {
	enabled bool
	answers map[string]*icp.SearchResult
	calls   []string
}

func (f *fakeLicenceICP) IsEnabled() bool { return f.enabled }

func (f *fakeLicenceICP) Search(_ context.Context, keyword string, _ []string, _, pageSize int) (*icp.SearchResult, error) {
	f.calls = append(f.calls, keyword)
	if result, ok := f.answers[keyword]; ok {
		return result, nil
	}
	return icpPageSized(icp.OutcomeOK, 0, pageSize), nil
}

// licencePage 造一页带备案号的响应：单位级号在主号字段，服务级号带 -N 序号。
func licencePage(outcome icp.GroupOutcome, total int, records ...icp.Record) *icp.SearchResult {
	return &icp.SearchResult{
		PageSize: 20,
		Total:    total,
		Groups:   []icp.TypeGroup{{Type: "web", Label: "网站备案", Outcome: outcome, Total: total, Results: records}},
	}
}

func licenceRecord(domain, main, service string) icp.Record {
	return icp.Record{Domain: domain, UnitName: "青海样例信息产业有限公司", MainLicence: main, ServiceLicence: service}
}

// evidenceFor 在证据列表里找某条关键词的证据。
func evidenceFor(evidence []Evidence, query string) *Evidence {
	for index := range evidence {
		if evidence[index].Query == query {
			return &evidence[index]
		}
	}
	return nil
}

// --- 基号切分 ---------------------------------------------------------------

// 只有末尾那一段"小数字"是服务序号：ICP 备案号与 B2 经营许可证的号码里都自带八位
// 数字段，按最后一段横线切会把 粤B2-20090059 切成 粤B2。
func TestLicenceBase(t *testing.T) {
	cases := []struct {
		name    string
		licence string
		base    string
		ok      bool
	}{
		{name: "服务级 ICP 备案号", licence: "京ICP备00000000号-1", base: "京ICP备00000000号", ok: true},
		{name: "单位级 ICP 备案号", licence: "京ICP备00000000号", base: "京ICP备00000000号", ok: true},
		{name: "两位服务序号", licence: "青ICP备05001236号-12", base: "青ICP备05001236号", ok: true},
		{name: "服务级 B2 许可证", licence: "粤B2-20090059-5", base: "粤B2-20090059", ok: true},
		{name: "单位级 B2 许可证不被切坏", licence: "粤B2-20090059", base: "粤B2-20090059", ok: true},
		{name: "两边空格", licence: " 青ICP备05001236号-2 ", base: "青ICP备05001236号", ok: true},
		{name: "空值", licence: "   ", ok: false},
		{name: "看不懂的号码", licence: "company-registry-2026", ok: false},
		{name: "横线后不是数字", licence: "京ICP备00000000号-abc", ok: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			base, ok := licenceBase(testCase.licence)
			assert.Equal(t, testCase.ok, ok)
			assert.Equal(t, testCase.base, base)
		})
	}
}

// --- 递归 -------------------------------------------------------------------

// 递归要捞的正是"同一个备案号下的其它网站"：上游按字符精确匹配，所以拿单位名查不到
// 它们，只能把 -1 / -2 / -3 … 逐个试过去。已经出现过的号码不再探第二次。
func TestLicenceRecursionFindsSiblingDomains(t *testing.T) {
	const unit = "青海样例信息产业有限公司"
	upstream := &fakeLicenceICP{enabled: true, answers: map[string]*icp.SearchResult{
		unit:               licencePage(icp.OutcomeOK, 1, licenceRecord("www.qinghai-stats.com.cn", "青ICP备05001236号", "青ICP备05001236号-1")),
		"青ICP备05001236号-2": licencePage(icp.OutcomeOK, 1, licenceRecord("ljxsdz.com", "青ICP备05001236号", "青ICP备05001236号-2")),
		"青ICP备05001236号-3": licencePage(icp.OutcomeOK, 1, licenceRecord("qh-bid.com.cn", "青ICP备05001236号", "青ICP备05001236号-3")),
	}}
	// 递归会多带回两个域名，引擎那一轮的搜索次数上限要跟着放宽：这个用例断言的是递归
	// 本身，不该被引擎预算的截断盖过去。
	limits := DefaultLimits()
	limits.MaxEngineSearches = 40
	service, _, _, _, clock := newTestService(t, Options{ICP: upstream, Limits: limits})

	run, err := service.Run(context.Background(), Request{UnitNames: []string{unit}})
	require.NoError(t, err)

	assert.Equal(t, []string{"qinghai-stats.com.cn", "ljxsdz.com", "qh-bid.com.cn"}, run.RootDomains)
	assert.Empty(t, run.Uncertain)
	assert.False(t, run.Truncated)

	// 已经出现过的号码不再花一次请求：-1 是从单位名那一页里回来的。
	assert.NotContains(t, upstream.calls, "青ICP备05001236号")
	assert.NotContains(t, upstream.calls, "青ICP备05001236号-1")
	assert.Contains(t, upstream.calls, "青ICP备05001236号-2")
	assert.Contains(t, upstream.calls, "青ICP备05001236号-3")

	// 探测同样按 ICP 的节奏发车，不插队。
	assert.Len(t, clock.sleeps, len(upstream.calls)-1)

	// 探测也是一条可追溯的证据：来源、关键词、结局、说明都在。
	byName := map[StageName]Stage{}
	for _, stage := range run.Stages {
		byName[stage.Name] = stage
	}
	probe := evidenceFor(byName[StageICP].Evidence, "青ICP备05001236号-2")
	require.NotNil(t, probe, "备案号探测必须留下自己的证据")
	assert.Equal(t, SourceICP, probe.Source)
	assert.Equal(t, KindICPFiling, probe.Kind)
	assert.Equal(t, string(icp.OutcomeOK), probe.Outcome)
	assert.Equal(t, 1, probe.Count)
	assert.Contains(t, probe.Detail, "青海样例信息产业有限公司")
	assert.Contains(t, strings.Join(byName[StageICP].Notes, "\n"), "licence recursion")
}

// 上限先到时不能当成"这个号下没有别的网站"：阶段降级为 partial，差额写进 uncertain。
func TestLicenceRecursionStopsAtProbeLimit(t *testing.T) {
	const unit = "青海样例信息产业有限公司"
	upstream := &fakeLicenceICP{enabled: true, answers: map[string]*icp.SearchResult{
		unit:               licencePage(icp.OutcomeOK, 1, licenceRecord("www.qinghai-stats.com.cn", "青ICP备05001236号", "青ICP备05001236号-1")),
		"青ICP备05001236号-2": licencePage(icp.OutcomeOK, 1, licenceRecord("ljxsdz.com", "青ICP备05001236号", "青ICP备05001236号-2")),
		"青ICP备05001236号-3": licencePage(icp.OutcomeOK, 1, licenceRecord("qh-bid.com.cn", "青ICP备05001236号", "青ICP备05001236号-3")),
		"青ICP备05001236号-4": licencePage(icp.OutcomeOK, 1, licenceRecord("unreached.com.cn", "青ICP备05001236号", "青ICP备05001236号-4")),
	}}
	limits := DefaultLimits()
	limits.ICPLicenceProbes = 2
	service, _, _, _, _ := newTestService(t, Options{ICP: upstream, Limits: limits})

	run, err := service.Run(context.Background(), Request{UnitNames: []string{unit}})
	require.NoError(t, err)

	assert.Contains(t, run.RootDomains, "ljxsdz.com")
	assert.Contains(t, run.RootDomains, "qh-bid.com.cn")
	assert.NotContains(t, run.RootDomains, "unreached.com.cn")
	assert.NotContains(t, upstream.calls, "青ICP备05001236号-4")

	uncertain := uncertainText(run.Uncertain, "\n")
	assert.Contains(t, uncertain, "probe limit of 2")
	assert.Contains(t, uncertain, "unknown rather than absent")
	assert.True(t, run.Truncated, "没探完的运行必须标截断")

	byName := map[StageName]Stage{}
	for _, stage := range run.Stages {
		byName[stage.Name] = stage
	}
	assert.Equal(t, StagePartial, byName[StageICP].Status)
}

// 探测拿到"未经验证的空列表"时：既不能说"这个号下没有别的网站"，也不能说"剩下的都
// 探过了"。停下、如实上报，不再继续打上游。
func TestLicenceRecursionUnverifiedEmptyIsNotAbsence(t *testing.T) {
	const unit = "青海样例信息产业有限公司"
	upstream := &fakeLicenceICP{enabled: true, answers: map[string]*icp.SearchResult{
		unit:               licencePage(icp.OutcomeOK, 1, licenceRecord("www.qinghai-stats.com.cn", "青ICP备05001236号", "青ICP备05001236号-1")),
		"青ICP备05001236号-2": licencePage(icp.OutcomeEmptyUnverified, 0),
		"青ICP备05001236号-3": licencePage(icp.OutcomeOK, 1, licenceRecord("qh-bid.com.cn", "青ICP备05001236号", "青ICP备05001236号-3")),
	}}
	service, _, _, _, _ := newTestService(t, Options{ICP: upstream})

	run, err := service.Run(context.Background(), Request{UnitNames: []string{unit}})
	require.NoError(t, err)

	uncertain := uncertainText(run.Uncertain, "\n")
	assert.Contains(t, uncertain, "unverified empty list")
	assert.NotContains(t, run.RootDomains, "qh-bid.com.cn")
	assert.NotContains(t, upstream.calls, "青ICP备05001236号-3")

	byName := map[StageName]Stage{}
	for _, stage := range run.Stages {
		byName[stage.Name] = stage
	}
	assert.Equal(t, StagePartial, byName[StageICP].Status)
}

// 名单里只带备案号（没有单位名、没有域名）的种子以前是"标着 ready 却什么都不查"。
// 现在它自己要先探一次，正好把外面带来的名单接上。
func TestCallerSuppliedLicenceIsProbed(t *testing.T) {
	upstream := &fakeLicenceICP{enabled: true, answers: map[string]*icp.SearchResult{
		"青ICP备05001236号-4": licencePage(icp.OutcomeOK, 1, licenceRecord("listed.com.cn", "青ICP备05001236号", "青ICP备05001236号-4")),
	}}
	service, _, _, _, _ := newTestService(t, Options{ICP: upstream})

	run, err := service.Run(context.Background(), Request{Subjects: []SubjectInput{{
		Licence: "青ICP备05001236号-4", Source: SourceExternalList, SourceRef: "list.csv",
	}}})
	require.NoError(t, err)

	require.Len(t, run.Subjects, 1)
	assert.Equal(t, SubjectReady, run.Subjects[0].Status)
	assert.Equal(t, []string{"listed.com.cn"}, run.RootDomains)
	assert.Equal(t, "青ICP备05001236号-4", upstream.calls[0], "调用方带来的备案号要先探它自己")
	// 证据里的种子标识不能是空字符串：只有备案号的种子用它自己的号码做标识。
	assert.Equal(t, "青ICP备05001236号-4", run.Subjects[0].Key())
}

// 认不出来的号码不装成"查过了"：留一条不确定说明，而不是静悄悄什么也不做。
func TestUnusableCallerLicenceIsReported(t *testing.T) {
	upstream := &fakeLicenceICP{enabled: true}
	service, _, _, _, _ := newTestService(t, Options{ICP: upstream})

	run, err := service.Run(context.Background(), Request{Subjects: []SubjectInput{{
		Licence: "company-registry-2026", Source: SourceExternalList,
	}}})
	require.NoError(t, err)

	assert.Empty(t, upstream.calls)
	assert.Empty(t, run.RootDomains)
	assert.Contains(t, uncertainText(run.Uncertain, "\n"), "not a recognisable filing licence")
}
