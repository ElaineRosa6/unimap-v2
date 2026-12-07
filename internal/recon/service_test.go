package recon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- 假上游 -----------------------------------------------------------------

type icpCall struct {
	Keyword  string
	Page     int
	PageSize int
}

type fakeICP struct {
	enabled bool
	pages   map[int]*icp.SearchResult
	// wideTotal 非零时，没在 pages 里显式写过的页按调用方请求的页宽返回整页：域名
	// 形如 d<页>-<序号>.cn，上游总数报这个值。真实上游要么给满一页，要么就是列表
	// 到底了；用"固定 1 条"的假数据会把覆盖判断测成另一回事。
	wideTotal int
	// evolving 是"同一个 pageNum 在不同时间返回不同行"的替身：按访问次序依次返回，
	// 用完之后一直返回最后一条。
	evolving map[int][]*icp.SearchResult
	visits   map[int]int
	err      error
	calls    []icpCall
}

func (f *fakeICP) IsEnabled() bool { return f.enabled }

func (f *fakeICP) Search(_ context.Context, keyword string, _ []string, page, pageSize int) (*icp.SearchResult, error) {
	f.calls = append(f.calls, icpCall{Keyword: keyword, Page: page, PageSize: pageSize})
	if f.err != nil {
		return nil, f.err
	}
	if list := f.evolving[page]; len(list) > 0 {
		if f.visits == nil {
			f.visits = map[int]int{}
		}
		index := f.visits[page]
		if index >= len(list) {
			index = len(list) - 1
		}
		f.visits[page]++
		return list[index], nil
	}
	if result, ok := f.pages[page]; ok {
		return result, nil
	}
	if f.wideTotal > 0 {
		domains := make([]string, 0, pageSize)
		for index := 0; index < pageSize; index++ {
			domains = append(domains, fmt.Sprintf("d%d-%d.cn", page, index))
		}
		return icpPageSized(icp.OutcomeOK, f.wideTotal, pageSize, domains...), nil
	}
	return icpPage(icp.OutcomeOK, 0), nil
}

// icpPageSized 与 icpPage 相同，但把返回体的 page_size 写成这一页实际用了多少条：
// 真实响应里的 page_size 就是"这次按多宽翻的页"。
func icpPageSized(outcome icp.GroupOutcome, total, pageSize int, domains ...string) *icp.SearchResult {
	result := icpPage(outcome, total, domains...)
	result.PageSize = pageSize
	return result
}

// icpPage 造一页备案响应：web 类型、给定 outcome、给定总数与域名。
func icpPage(outcome icp.GroupOutcome, total int, domains ...string) *icp.SearchResult {
	records := make([]icp.Record, 0, len(domains))
	for _, domain := range domains {
		records = append(records, icp.Record{Domain: domain, UnitName: "样例单位"})
	}
	return &icp.SearchResult{
		PageSize: 20,
		Total:    total,
		Groups: []icp.TypeGroup{{
			Type: "web", Label: "网站备案", Outcome: outcome, Total: total, Results: records,
		}},
	}
}

type engineCall struct {
	Engine   string
	Query    string
	PageSize int
}

type fakeEngines struct {
	assets map[string][]Asset
	// byQuery 让同一个引擎对不同查询回不同的资产。回灌测试要它：一条静态资产列表
	// 只能撑两轮（第二轮归一回第一轮的根域就断了），要三轮以上必须每条查询各回各的。
	byQuery map[string][]Asset
	errs    map[string]error
	// errorKinds 模拟引擎适配器挂在错误链上的凭据结论：executor 在拍平成
	// 字符串之前把它提取成 ErrorKind，recon 直接按它分类。
	errorKinds map[string]string
	calls      []engineCall
}

func (f *fakeEngines) Search(_ context.Context, queries map[string]string, opts EngineSearchOptions) (*EngineQueryResult, error) {
	result := &EngineQueryResult{Sources: map[string]EngineSource{}}
	for engine, query := range queries {
		f.calls = append(f.calls, engineCall{Engine: engine, Query: query, PageSize: opts.PageSize})
		if err := f.errs[engine]; err != nil {
			result.Sources[engine] = EngineSource{Engine: engine, Error: err.Error(), ErrorKind: f.errorKinds[engine], Outcome: "failed"}
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", engine, err))
			result.Outcome = "partial"
			continue
		}
		assets := f.assets[engine]
		if len(assets) == 0 {
			assets = f.byQuery[query]
		}
		result.Assets = append(result.Assets, assets...)
		result.Sources[engine] = EngineSource{Engine: engine, TotalAssets: len(assets), Outcome: "succeeded", CredentialID: engine + "#test"}
	}
	if result.Outcome == "" {
		result.Outcome = "succeeded"
	}
	return result, nil
}

type fakeResolver struct {
	hosts map[string][]string
	errs  map[string]error
	calls []string
}

func (f *fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	f.calls = append(f.calls, host)
	if err := f.errs[host]; err != nil {
		return nil, err
	}
	return f.hosts[host], nil
}

type fakeExternal struct {
	label   string
	enabled bool
	names   []string
	err     error
	calls   []string
}

func (f *fakeExternal) Name() string  { return f.label }
func (f *fakeExternal) Enabled() bool { return f.enabled }
func (f *fakeExternal) Caveat() string {
	return "test source discloses the seed domain"
}

func (f *fakeExternal) Lookup(_ context.Context, domain string) ([]string, error) {
	f.calls = append(f.calls, domain)
	if f.err != nil {
		return nil, f.err
	}
	return f.names, nil
}

// fakeClock 是可控时钟：sleep 会把时间往前推，节流因此可以断言而不必真的等。
type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

// newTestService 装配一个全假上游的服务，返回服务与各假件以便断言。
func newTestService(t *testing.T, opts Options) (*Service, *fakeICP, *fakeEngines, *fakeResolver, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	icpClient := &fakeICP{enabled: true, pages: map[int]*icp.SearchResult{}}
	engines := &fakeEngines{assets: map[string][]Asset{}, byQuery: map[string][]Asset{}, errs: map[string]error{}, errorKinds: map[string]string{}}
	resolver := &fakeResolver{hosts: map[string][]string{}, errs: map[string]error{}}
	if opts.ICP == nil {
		opts.ICP = icpClient
	}
	if opts.Engines == nil {
		opts.Engines = engines
	}
	if opts.Resolver == nil {
		opts.Resolver = resolver
	}
	opts.Now = clock.Now
	opts.Sleep = clock.Sleep
	if opts.Limits == (Limits{}) {
		opts.Limits = DefaultLimits()
	}
	return NewService(opts), icpClient, engines, resolver, clock
}

// --- 用例 -------------------------------------------------------------------

func TestServiceEnabledRequiresAUsableChannel(t *testing.T) {
	assert.False(t, NewService(Options{}).Enabled(), "没有任何通道时不能注册 expand_entity")

	engines := &fakeEngines{assets: map[string][]Asset{}, byQuery: map[string][]Asset{}, errs: map[string]error{}, errorKinds: map[string]string{}}
	assert.True(t, NewService(Options{Engines: engines}).Enabled(),
		"nil 允许列表是显式装配/测试的不限制语义")
	assert.False(t, NewService(Options{Engines: engines, EngineNames: []string{}}).Enabled(),
		"空允许列表表示一台引擎都没启用，不能只因为门面非 nil 就注册工具")

	company := newFakeCompany()
	assert.True(t, NewService(Options{Company: company}).Enabled(),
		"企业数据通道可用时，品牌简称与股权阶段仍有执行能力")
	company.enabled = false
	assert.False(t, NewService(Options{Company: company}).Enabled(),
		"已装配但开关关闭的企业数据通道不算可用")
}

// 完整链路要能逐阶段追溯：每个阶段都有证据、每条证据都带来源与时间，域名从备案
// 记录里来，资产去重后带来源，关联推断带置信度。
func TestRunProducesTraceableStagesAndSources(t *testing.T) {
	service, icpClient, engines, resolver, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1, MaxRootDomains: 4}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 3, "www.qq.com", "qq.com", "cdn.qq.com")
	resolver.hosts["qq.com"] = []string{"203.0.113.10", "203.0.113.11"}
	engines.assets["fofa"] = []Asset{
		{IP: "203.0.113.10", Port: 443, Protocol: "https", Host: "qq.com", Title: "腾讯首页门户网站", Source: "fofa", Cert: "cert-fingerprint-1"},
		{IP: "203.0.113.10", Port: 443, Protocol: "https", Host: "qq.com", Source: "fofa"},
		{IP: "203.0.113.99", Port: 443, Protocol: "https", Host: "static.qq.com", Source: "fofa", Cert: "cert-fingerprint-1"},
	}

	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	require.Len(t, run.Subjects, 1)
	assert.Equal(t, SubjectReady, run.Subjects[0].Status)
	assert.Equal(t, []string{"qq.com"}, run.RootDomains)

	byName := map[StageName]Stage{}
	for _, stage := range run.Stages {
		byName[stage.Name] = stage
		require.NotEmpty(t, stage.Status, "阶段 %s 必须有状态", stage.Name)
		for _, evidence := range stage.Evidence {
			assert.NotEmpty(t, evidence.Source, "evidence in %s must name its source", stage.Name)
			assert.False(t, evidence.At.IsZero(), "evidence in %s must carry a timestamp", stage.Name)
		}
	}
	assert.Equal(t, StageCompleted, byName[StageInput].Status)
	assert.Equal(t, StageCompleted, byName[StageICP].Status)
	assert.Equal(t, StageCompleted, byName[StageDNS].Status)
	assert.Equal(t, StageCompleted, byName[StageEngines].Status)
	assert.Equal(t, StageSkipped, byName[StageExternal].Status, "没有配置外部来源就是 skipped")
	assert.Equal(t, StageCompleted, byName[StageCorrelate].Status)

	require.Len(t, byName[StageICP].Evidence, 1)
	assert.Equal(t, SourceICP, byName[StageICP].Evidence[0].Source)
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", byName[StageICP].Evidence[0].Query)
	assert.Equal(t, string(icp.OutcomeOK), byName[StageICP].Evidence[0].Outcome)

	require.NotEmpty(t, byName[StageEngines].Evidence)
	assert.Equal(t, `domain="qq.com"`, byName[StageEngines].Evidence[0].Query)
	assert.Equal(t, "fofa", byName[StageEngines].Evidence[0].Source)

	// 去重：三条引擎资产里两条是同一个 ip:port，外加一条 DNS 主机级资产。
	assert.Equal(t, 4, run.AssetCount)
	assert.Greater(t, run.DedupeRate, 0.0)

	require.Len(t, run.Relations, 1)
	assert.Equal(t, RelationSameCertificate, run.Relations[0].Kind)
	assert.InDelta(t, 0.5, run.Relations[0].Confidence, 0.001)
	assert.Contains(t, run.Relations[0].Caveat, "not a fact")

	assert.Empty(t, run.Uncertain)
	assert.False(t, run.Truncated)
}

// 翻页要有节流：第二条 ICP 请求之前必须等满一个间隔。
func TestRunThrottlesICPPaging(t *testing.T) {
	service, icpClient, _, _, clock := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1}),
	})
	// 上游报 80 条、页宽 40：第 2 页翻完刚好覆盖，所以只会发两次请求。
	icpClient.wideTotal = 80

	_, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	require.Len(t, icpClient.calls, 2)
	assert.Equal(t, DefaultLimits().ICPPageSize, icpClient.calls[0].PageSize,
		"默认按适配器上限翻页：页越宽，同一个主体的请求次数越少")
	require.Len(t, clock.sleeps, 1)
	assert.GreaterOrEqual(t, clock.sleeps[0], 2*time.Second, "ICP 请求之间至少隔 2 秒")
}

// 翻页上限先到时不能报 completed：上游报 1691 条、每个主体只翻 5 页，阶段要降级并把差额写进不确定。
func TestRunMarksICPPagingCapAsIncomplete(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1}),
	})
	icpClient.wideTotal = 1691

	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	require.Len(t, icpClient.calls, 5, "默认每个主体最多翻 5 页")
	for _, stage := range run.Stages {
		if stage.Name == StageICP {
			assert.Equal(t, StagePartial, stage.Status, "只翻到上游列表的一个前缀")
		}
	}
	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "page cap of 5 page(s) of 40")
	assert.Contains(t, joined, "sample of the filings rather than a stable full list", "合并多页时要说明上游顺序不稳定")
	assert.Contains(t, joined, "200 record(s) were read, 1691 the upstream reports, so the remaining 1491 are unknown rather than absent")
	assert.Contains(t, joined, "per round after 1 round(s)")
	assert.NotContains(t, joined, "narrower than requested", "上游给满了页，就不该报页宽异常")
	assert.True(t, run.Truncated, "翻页上限属于这次没跑完")
}

// 正好翻完不是截断：最后一页就报满上游总量时，阶段仍然是 completed。
func TestRunKeepsICPCompletedWhenPagingEndsExactly(t *testing.T) {
	// 根域名上限单独放宽：这一条测的是 ICP 翻页是否收工，根域名截断是另一条规则，
	// 一页 40 条本来就会超过默认的 20 个根域名。
	configured := DefaultLimits()
	configured.MaxRootDomains = 200
	configured.MaxEngineSearches = 200
	configured.MaxHTTPRequests = 400
	service, icpClient, _, _, _ := newTestService(t, Options{
		Limits: configured.Narrow(Request{MaxSubjects: 1}),
	})
	// 页宽 40、上游报 120 条：第 3 页正好翻完，不是截断。
	icpClient.wideTotal = 120

	run, err := service.Run(context.Background(), Request{
		UnitNames: []string{"深圳市腾讯计算机系统有限公司"},
		Engines:   []string{"fofa"},
	})
	require.NoError(t, err)

	require.Len(t, icpClient.calls, 3)
	for _, stage := range run.Stages {
		if stage.Name == StageICP {
			assert.Equal(t, StageCompleted, stage.Status)
		}
	}
	assert.NotContains(t, uncertainText(run.Uncertain, " | "), "page cap")
	assert.False(t, run.Truncated, "uncertain=%v", run.Uncertain)
}

// 上游对同一个 pageNum 在不同时间返回不同的行：第二轮从第 1 页重扫一遍，把第一轮没看到
// 的记录并进来。轮数默认是 1，只有调用方显式加深才会多扫。
func TestRunSecondICPRoundMergesRowsTheFirstRoundMissed(t *testing.T) {
	service, icpClient, _, _, clock := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1, MaxICPPages: 2, ICPRounds: 2}),
	})
	icpClient.evolving = map[int][]*icp.SearchResult{
		1: {icpPage(icp.OutcomeOK, 100, "d1.cn"), icpPage(icp.OutcomeOK, 100, "d3.cn")},
		2: {icpPage(icp.OutcomeOK, 100, "d2.cn"), icpPage(icp.OutcomeOK, 100, "d4.cn")},
	}

	run, err := service.Run(context.Background(), Request{
		UnitNames:   []string{"深圳市腾讯计算机系统有限公司"},
		MaxICPPages: 2,
		ICPRounds:   2,
	})
	require.NoError(t, err)

	require.Len(t, icpClient.calls, 4, "两轮各翻两页")
	gotPages := []int{icpClient.calls[0].Page, icpClient.calls[1].Page, icpClient.calls[2].Page, icpClient.calls[3].Page}
	assert.Equal(t, []int{1, 2, 1, 2}, gotPages, "新一轮要从第 1 页重新开始")
	assert.ElementsMatch(t, []string{"d1.cn", "d2.cn", "d3.cn", "d4.cn"}, run.RootDomains)
	// 多扫一轮不能顺带放松节流：四次请求之间仍然是三个间隔。
	require.Len(t, clock.sleeps, 3)
	for _, slept := range clock.sleeps {
		assert.GreaterOrEqual(t, slept, 2*time.Second, "每一轮都要守同一个最小间隔")
	}
	assert.Contains(t, stageNotes(run), "round 2 for", "重扫要在阶段记录里说明理由")
	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "page cap of 2 page(s) of 40 per round after 2 round(s)")
	assert.Contains(t, joined, "4 record(s) were read, 100 the upstream reports, so the remaining 96 are unknown rather than absent")
	assert.Contains(t, joined, "over 2 round(s) were merged and deduped")
	assert.True(t, run.Truncated, "上游报 100 条、这次只读到 4 条，仍然属于没跑完")
}

// 页宽是"尽量大、次数尽量少"的一半：默认页宽就是适配器的上限，节奏与每分钟上限对齐。
func TestDefaultICPPagingPrefersTheWidestPageAndThePermittedPace(t *testing.T) {
	limits := DefaultLimits()

	assert.Equal(t, icp.MaxPageSize, limits.ICPPageSize, "默认页宽取适配器上限：同一个主体的请求次数因此减半")
	assert.Equal(t, icp.MaxPageSize, limits.ICPPageSizeMax, "页宽的上限就是适配器上限，没有更大的档")
	assert.Equal(t, 3000, limits.ICPMinIntervalMS)
	assert.Equal(t, icp.DefaultMaxPerMinute, 60_000/limits.ICPMinIntervalMS,
		"最小间隔要和 ICP 客户端的每分钟上限对得上，避免打满窗口再干等")
}

// 上游没给满一页时，覆盖判断按实际页宽算：拿请求页宽算会提前判成"翻完了"。
func TestRunDoesNotTreatAShortPageAsTheEndOfTheList(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1, MaxICPPages: 2}),
	})
	// 每页只回 1 条，上游却报 10 条：这一页显然不是列表结尾。
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 10, "d1.cn")
	icpClient.pages[2] = icpPage(icp.OutcomeOK, 10, "d2.cn")

	run, err := service.Run(context.Background(), Request{
		UnitNames:   []string{"深圳市腾讯计算机系统有限公司"},
		MaxICPPages: 2,
	})
	require.NoError(t, err)

	require.Len(t, icpClient.calls, 2, "没翻完就继续翻，不能在第 1 页就收工")
	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "narrower than requested")
	assert.Contains(t, joined, "page cap of 2 page(s) of 40")
	assert.True(t, run.Truncated)
}

// 上游报的总量就是这一页的条数时，一条也算翻完：宽页不等于必须凑满一页。
func TestRunFinishesWhenTheUpstreamTotalIsReached(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "d1.cn")

	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	assert.Len(t, icpClient.calls, 1)
	assert.NotContains(t, uncertainText(run.Uncertain, " | "), "narrower than requested",
		"上游报 1 条、回来 1 条：列表到底了，不是页宽异常")
	for _, stage := range run.Stages {
		if stage.Name == StageICP {
			assert.Equal(t, StageCompleted, stage.Status)
		}
	}
}

// 被限流就不再开新轮：多扫一轮是"再试一次覆盖"，不是"再打一遍上游"。
func TestRunDoesNotStartAnotherICPRoundAfterRateLimit(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1, MaxICPPages: 2, ICPRounds: 3}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeRateLimited, 0)

	run, err := service.Run(context.Background(), Request{
		UnitNames: []string{"深圳市腾讯计算机系统有限公司"},
		ICPRounds: 3,
	})
	require.NoError(t, err)

	assert.Len(t, icpClient.calls, 1, "被限流就停在这个主体上，不再重扫")
	assert.Contains(t, uncertainText(run.Uncertain, " | "), "rate limiting")
	assert.False(t, run.Truncated)
}

// 口径：调用方可以调小也可以上调，但夹在部署配置值上；翻页深度与轮数另有独立硬上限。
// 所以同一份 DefaultLimits() 下，调大被夹回配置值（=内置默认值），而把配置值抬高之后
// 同一请求就能通过——这正是"部署方定天花板，调用方定用多少"。
func TestNarrowRaisesAndLowersWithinConfiguredValue(t *testing.T) {
	asked := DefaultLimits().Narrow(Request{MaxSubjects: 1, MaxICPPages: 9999, ICPRounds: 99, MaxRootDomains: 9999})
	assert.Equal(t, DefaultLimits().ICPPagesHardMax, asked.ICTPagesPerSubject, "翻页深度调到部署硬上限")
	assert.Equal(t, DefaultLimits().ICPScanRoundsMax, asked.ICPScanRounds, "扫描轮数调到部署硬上限")
	assert.Equal(t, DefaultLimits().MaxRootDomains, asked.MaxRootDomains, "没有硬上限的项目被夹回配置值")

	deeper := DefaultLimits().Narrow(Request{MaxICPPages: 60, ICPRounds: 2})
	assert.Equal(t, 60, deeper.ICTPagesPerSubject)
	assert.Equal(t, 2, deeper.ICPScanRounds)

	byDefault := DefaultLimits().Narrow(Request{})
	assert.Equal(t, DefaultLimits().ICTPagesPerSubject, byDefault.ICTPagesPerSubject, "不显式加深就还是默认深度")
	assert.Equal(t, DefaultLimits().ICPScanRounds, byDefault.ICPScanRounds)
}

// 部署方把配置值抬高之后，调用方原来被夹回的请求就能通过——上限跟着配置走，
// 不跟着请求走。这条是上一条的对照面，单独钉住防止"夹回配置值"被实现成写死默认值。
func TestNarrowFollowsTheConfiguredValueNotTheBuiltInDefault(t *testing.T) {
	configured := DefaultLimits()
	configured.MaxRootDomains = 200
	configured.MaxEngineSearches = 100
	configured.MaxAssets = 20000
	configured.MaxHTTPRequests = 1000
	configured.MaxEquityCompanies = 50
	configured.ICPLicenceVariants = 20
	configured.ICPLicenceProbes = 200
	configured.Deadline = 3600 * time.Second

	asked := configured.Narrow(Request{
		MaxRootDomains: 150, MaxEngineSearches: 80, MaxAssets: 5000,
		MaxHTTPRequests: 300, MaxEquityCompanies: 10, MaxICPLicenceVariants: 8,
		MaxICPLicenceProbes: 40, DeadlineSeconds: 1800,
	})
	assert.Equal(t, 150, asked.MaxRootDomains, "配置值之内，请求值生效")
	assert.Equal(t, 80, asked.MaxEngineSearches)
	assert.Equal(t, 5000, asked.MaxAssets)
	assert.Equal(t, 300, asked.MaxHTTPRequests)
	assert.Equal(t, 10, asked.MaxEquityCompanies)
	assert.Equal(t, 8, asked.ICPLicenceVariants)
	assert.Equal(t, 40, asked.ICPLicenceProbes)
	assert.Equal(t, 1800*time.Second, asked.Deadline)

	over := configured.Narrow(Request{MaxRootDomains: 9999, MaxAssets: 999999})
	assert.Equal(t, 200, over.MaxRootDomains, "超出配置值仍被夹回")
	assert.Equal(t, 20000, over.MaxAssets)

	below := configured.Narrow(Request{MaxRootDomains: 3})
	assert.Equal(t, 3, below.MaxRootDomains, "调小仍然有效")

	// 期限与其它上限同一口径：部署把配置值抬到 3600 秒后，请求 3000 秒就能通过。
	longer := configured.Narrow(Request{DeadlineSeconds: 3000})
	assert.Equal(t, 3000*time.Second, longer.Deadline, "部署抬高后期限可以上调")
	pastCeiling := configured.Narrow(Request{DeadlineSeconds: 99999})
	assert.Equal(t, 3600*time.Second, pastCeiling.Deadline, "超出配置值仍被夹回")
}

// 回灌轮数按"部署方定天花板"的口子夹取：部署配 2，调用方可以要 1 或 2；部署配 0
// （默认）时单次请求也开不起来。0 与其它项一样表示"没写"——否则每个不带这个字段的
// 请求都会把部署方开的回灌悄悄关掉。
func TestNarrowTreatsRecursionRoundsZeroAsDisableNotUnset(t *testing.T) {
	off := DefaultLimits().Narrow(Request{RecursionRounds: 3})
	assert.Equal(t, 0, off.MaxRecursionRounds, "部署没开就是没开，单次请求开不起来")
	assert.Equal(t, 0, DefaultLimits().Narrow(Request{}).MaxRecursionRounds, "默认关闭")

	configured := DefaultLimits()
	configured.MaxRecursionRounds = 2
	assert.Equal(t, 1, configured.Narrow(Request{RecursionRounds: 1}).MaxRecursionRounds, "配置值之内请求值生效")
	assert.Equal(t, 2, configured.Narrow(Request{RecursionRounds: 9}).MaxRecursionRounds, "超出配置值被夹回")
	assert.Equal(t, 2, configured.Narrow(Request{}).MaxRecursionRounds, "不显式写就用配置值")
}

// stageNotes 把所有阶段的记录拼起来，便于断言"这次运行说了什么"。
func stageNotes(run *RunResult) string {
	notes := make([]string, 0, len(run.Stages))
	for _, stage := range run.Stages {
		notes = append(notes, stage.Notes...)
	}
	return strings.Join(notes, " | ")
}

// 上游说有记录、这一页却一条域名都提不出来时，同样不能算完成。
func TestRunMarksSilentlyEmptyICPPagesAsIncomplete(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1}),
	})
	icpClient.wideTotal = 1691
	icpClient.pages[5] = icpPage(icp.OutcomeOK, 1691)

	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "no extractable domain while the upstream reports 1691 record(s)")
	for _, stage := range run.Stages {
		if stage.Name == StageICP {
			assert.Equal(t, StagePartial, stage.Status)
		}
	}
	assert.True(t, run.Truncated)
}

// 上游限流导致的空页必须标成"不确定"，不能当成"确实没有"。
func TestRunMarksRateLimitedICPAsUncertain(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{})
	icpClient.pages[1] = icpPage(icp.OutcomeRateLimited, 0)

	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	assert.NotEmpty(t, run.Uncertain)
	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "rate limiting")
	assert.Contains(t, joined, "Not an empty result")
	assert.False(t, run.Truncated, "限流是上游状态，不是预算截断")
	for _, stage := range run.Stages {
		if stage.Name == StageICP {
			assert.NotEqual(t, StageCompleted, stage.Status)
		}
	}
}

// 200 空结果同样不能被读成"没有备案"。
func TestRunMarksUnverifiedEmptyICPPageAsUncertain(t *testing.T) {
	service, icpClient, _, _, _ := newTestService(t, Options{})
	icpClient.pages[1] = icpPage(icp.OutcomeEmptyUnverified, 0)

	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "unverified empty list")
	assert.Contains(t, joined, "must not be read as 'no filing'")
}

// 预算用尽时返回部分结果与原因，不把截断当全量完成。
func TestRunStopsAtBudgetAndReportsTruncation(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: DefaultLimits().Narrow(Request{MaxSubjects: 1, MaxEngineSearches: 1}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 2, "qq.com", "tencent.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Source: "fofa"}}
	engines.assets["hunter"] = []Asset{{IP: "203.0.113.11", Port: 443, Source: "hunter"}}

	run, err := service.Run(context.Background(), Request{
		UnitNames: []string{"深圳市腾讯计算机系统有限公司"},
		Engines:   []string{"fofa", "hunter"},
	})
	require.NoError(t, err)

	assert.True(t, run.Truncated)
	assert.Equal(t, 1, len(engines.calls), "只允许发出一次引擎搜索")
	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, BudgetEngineSearches)
	assert.Equal(t, 1, run.Budget.Used[BudgetEngineSearches])
}

// 没有企业数据通道时，只有品牌简称的种子一个请求都不发：这不是"查过没结果"，而是
// "还不能查"——简称要落成完整企业名，只有企业数据通道能做到。
func TestRunDoesNotQueryWhenSeedNeedsResolution(t *testing.T) {
	service, icpClient, engines, resolver, _ := newTestService(t, Options{})

	run, err := service.Run(context.Background(), Request{Keyword: "腾讯"})
	require.NoError(t, err)

	assert.Empty(t, icpClient.calls)
	assert.Empty(t, engines.calls)
	assert.Empty(t, resolver.calls)
	assert.Empty(t, run.RootDomains)
	assert.NotEmpty(t, run.Uncertain)
	assert.Equal(t, SubjectNeedsResolution, run.Subjects[0].Status)

	equity := stageByName(t, run, StageEquity)
	assert.Equal(t, StageSkipped, equity.Status)
	assert.Contains(t, equity.Summary, "no company data channel is configured")
}

// 外部来源要两个开关都打开才执行；只开配置、运行没选，就不查第二条。
func TestRunRequiresExplicitOptInForExternalSources(t *testing.T) {
	source := &fakeExternal{label: "crt.sh", enabled: true, names: []string{"a.qq.com", "b.qq.com"}}
	service, icpClient, _, resolver, _ := newTestService(t, Options{
		External: []ExternalSource{source},
		Limits:   DefaultLimits().Narrow(Request{MaxSubjects: 1}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	resolver.hosts["qq.com"] = []string{"203.0.113.10"}

	withoutOptIn, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)
	assert.Empty(t, source.calls, "没有显式选择就不能查第三方来源")
	for _, stage := range withoutOptIn.Stages {
		if stage.Name == StageExternal {
			assert.Equal(t, StageSkipped, stage.Status)
			assert.Contains(t, strings.Join(stage.Notes, " "), "disclose")
		}
	}

	withOptIn, err := service.Run(context.Background(), Request{
		UnitNames:              []string{"深圳市腾讯计算机系统有限公司"},
		IncludeExternalSources: true,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"qq.com"}, source.calls)
	assert.Equal(t, 2, countAssetsFrom(withOptIn.Assets, "crt.sh"))
	for _, stage := range withOptIn.Stages {
		if stage.Name == StageExternal {
			assert.Equal(t, StageCompleted, stage.Status)
			require.Len(t, stage.Evidence, 1)
			assert.Equal(t, "crt.sh", stage.Evidence[0].Source)
		}
	}
}

// 配置里关掉的第三方来源不会被调用，阶段标 skipped 并说明原因。
func TestRunSkipsDisabledExternalSource(t *testing.T) {
	source := &fakeExternal{label: "crt.sh", enabled: false, names: []string{"a.qq.com"}}
	service, icpClient, _, _, _ := newTestService(t, Options{External: []ExternalSource{source}})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")

	run, err := service.Run(context.Background(), Request{
		UnitNames:              []string{"深圳市腾讯计算机系统有限公司"},
		IncludeExternalSources: true,
	})
	require.NoError(t, err)
	assert.Empty(t, source.calls)
	for _, stage := range run.Stages {
		if stage.Name == StageExternal {
			assert.Equal(t, StageSkipped, stage.Status)
			assert.Contains(t, stage.Summary, "disabled")
		}
	}
}

// 名单解析失败是调用方输入错误：返回 error，不发任何请求。
func TestRunRejectsUnparsableSubjectList(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{})
	_, err := service.Run(context.Background(), Request{SubjectList: "not,a,usable,list\n1,2,3,4\n"})
	require.Error(t, err)
	assert.Empty(t, icpClient.calls)
	assert.Empty(t, engines.calls)
}

// ICP 失败是"这次不知道"，不是"没有资产"：阶段状态与不确定项都要说出来。
func TestRunReportsICPFailureWithoutFailingTheRun(t *testing.T) {
	// 两个种子（完整单位名 + 已确认根域名），所以主体上限放到 2：默认的 1 会按顺序
	// 丢掉第二个，那正是另一条被单独验证的规则。
	limits := DefaultLimits()
	limits.MaxSubjects = 2
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: limits})
	icpClient.err = errors.New("upstream unreachable")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{
		UnitNames:   []string{"深圳市腾讯计算机系统有限公司"},
		RootDomains: []string{"qq.com"},
		Engines:     []string{"fofa"},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, len(engines.calls), "ICP 失败不影响已经给出的根域名继续查询，单位名也照样查")
	assert.Contains(t, uncertainText(run.Uncertain, " | "), "ICP query")
}

// 没有引擎模板的引擎名被忽略，阶段标 skipped 而不是发一次注定失败的查询。
func TestRunSkipsEnginesWithoutTemplates(t *testing.T) {
	service, _, engines, _, _ := newTestService(t, Options{})
	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"nope"}})
	require.NoError(t, err)
	assert.Empty(t, engines.calls)
	for _, stage := range run.Stages {
		if stage.Name == StageEngines {
			assert.Equal(t, StageSkipped, stage.Status)
			assert.Contains(t, stage.Summary, "template")
		}
	}
}

func countAssetsFrom(assets []Asset, source string) int {
	count := 0
	for _, asset := range assets {
		for _, name := range asset.Sources {
			if name == source {
				count++
				break
			}
		}
	}
	return count
}

// 引擎页宽是配置说了算的（recon.engine_page_size）：配 50 就必须按 50 条一次发给
// 上游，停在写死的 20 条会让"调大页宽"这个旋钮无声失效。
func TestEngineStageUsesConfiguredPageSize(t *testing.T) {
	limits := DefaultLimits()
	limits.EnginePageSize = 50
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxSubjects: 1, MaxRootDomains: 4}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "www.qq.com", "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "qq.com", Source: "fofa"}}

	_, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	require.NotEmpty(t, engines.calls, "引擎阶段应当发起搜索")
	for _, call := range engines.calls {
		assert.Equal(t, 50, call.PageSize, "每次引擎搜索都要按配置的页宽取")
	}
}

// 单位名是股权阶段新发现的子公司唯一有的东西（没有域名）。域名模板对它们一条查询
// 都发不出去，所以单位名要按 org 语法单独查一轮。
func TestEngineStageQueriesUnitNameAsOrg(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxSubjects = 2
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxRootDomains: 4}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Source: "fofa"}}

	_, err := service.Run(context.Background(), Request{
		UnitNames:   []string{"深圳市腾讯计算机系统有限公司"},
		RootDomains: []string{"qq.com"},
		Engines:     []string{"fofa"},
	})
	require.NoError(t, err)

	queries := make([]string, 0, len(engines.calls))
	for _, call := range engines.calls {
		queries = append(queries, call.Query)
	}
	assert.Contains(t, queries, `domain="qq.com"`, "根域名照旧按域名模板查")
	assert.Contains(t, queries, `org="深圳市腾讯计算机系统有限公司"`, "单位名要按 org 模板查")
}

// 单位名里的引号必须转义：不转义的话整句语法失效，而失效的样子是"这台引擎这次
// 没结果"，看不出是语句写坏了。
func TestOrgQueryEscapesQuotesInUnitName(t *testing.T) {
	query, ok := OrgQuery("fofa", `北京"测试"科技有限公司`)
	require.True(t, ok)
	assert.Equal(t, `org="北京\"测试\"科技有限公司"`, query)

	query, ok = OrgQuery("quake", `back\slash`)
	require.True(t, ok)
	assert.Equal(t, `org:"back\\slash"`, query)
}

// 只有 needs_resolution 的种子不查 org：那是品牌简称，上游是字符精确匹配，拿简称
// 去查正是高误报的那一类，而且它会把"查过了没有"和"还没到能查的程度"混成一件事。
func TestEngineStageSkipsOrgQueryForUnresolvedSeeds(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxSubjects = 2
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: limits})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")

	// 只给品牌简称：没有企业数据通道，它落不成完整单位名，只能是 needs_resolution。
	run, err := service.Run(context.Background(), Request{
		Keyword:     "腾讯",
		RootDomains: []string{"qq.com"},
		Engines:     []string{"fofa"},
	})
	require.NoError(t, err)

	for _, call := range engines.calls {
		assert.NotContains(t, call.Query, "org=", "简称不该被拿去查 org")
	}
	assert.Equal(t, 1, len(engines.calls), "只有域名那一次查询")

	keywordSubject := Subject{}
	for _, subject := range run.Subjects {
		if subject.Source == SourceCallerKeyword {
			keywordSubject = subject
		}
	}
	require.Equal(t, "腾讯", keywordSubject.UnitName, "简称种子要在产出里")
	assert.Equal(t, SubjectNeedsResolution, keywordSubject.Status, "简称种子仍标记为还不能查")
}

// 没有 org 模板的引擎（DayDayMap）走已有的 ok=false 出口被跳过，不猜一句语法去
// 白发一次必失败的请求。
func TestEngineStageSkipsEnginesWithoutOrgTemplate(t *testing.T) {
	_, ok := OrgQuery("daydaymap", "深圳市腾讯计算机系统有限公司")
	assert.False(t, ok, "DayDayMap 没有 org 类字段，不该有模板")

	_, ok = OrgQuery("censys", "深圳市腾讯计算机系统有限公司")
	assert.False(t, ok, "Censys 只有 AS 名，那是网络运营商而不是资产归属方，不该有 org 模板")

	_, ok = OrgQuery("fofa", "  ")
	assert.False(t, ok, "空单位名不该生成查询")

	_, ok = OrgQuery("nope", "深圳市腾讯计算机系统有限公司")
	assert.False(t, ok, "不存在的引擎不该有模板")
}

// 域名与单位名两类对象的搜索都计入同一次预算：多加一类对象不该让总量上限失效。
func TestEngineStageOrgQueriesShareTheSearchBudget(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxSubjects = 2
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxRootDomains: 4, MaxEngineSearches: 2}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{
		UnitNames:   []string{"深圳市腾讯计算机系统有限公司"},
		RootDomains: []string{"qq.com"},
		Engines:     []string{"fofa"},
	})
	require.NoError(t, err)

	assert.Equal(t, 2, len(engines.calls), "域名与单位名加起来仍受 MaxEngineSearches 约束")
	assert.Equal(t, 2, run.Budget.Used[BudgetEngineSearches], "两次搜索都要计进同一个预算")
}

// 同一个单位名从名单和 --unit-name 两处进来时只查一次：两倍的上游开销、两条一模一样
// 的证据，都是白给。
func TestEngineStageDeduplicatesRepeatedUnitNames(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxSubjects = 2
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxRootDomains: 4, MaxEngineSearches: 10}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Source: "fofa"}}

	_, err := service.Run(context.Background(), Request{
		UnitNames:   []string{"深圳市腾讯计算机系统有限公司", "深圳市腾讯计算机系统有限公司"},
		RootDomains: []string{"qq.com"},
		Engines:     []string{"fofa"},
	})
	require.NoError(t, err)

	queries := make([]string, 0, len(engines.calls))
	for _, call := range engines.calls {
		queries = append(queries, call.Query)
	}
	orgQueries := 0
	for _, query := range queries {
		if strings.HasPrefix(query, "org=") {
			orgQueries++
		}
	}
	assert.Equal(t, 1, orgQueries, "同一个单位名只查一次")
	assert.Len(t, engines.calls, 2, "域名一次 + 单位名一次")
}

// --- 回灌 -------------------------------------------------------------------

// recursionLimits 造一份开了回灌的上限：域名来源只有 ICP 一页，主体 1 个。
func recursionLimits(rounds int) Limits {
	limits := DefaultLimits()
	limits.MaxRecursionRounds = rounds
	return limits.Narrow(Request{MaxSubjects: 1, MaxRootDomains: 4, MaxEngineSearches: 10})
}

// 默认 0 轮时行为与从前完全一致：没有回灌种子，没有多出来的查询。
func TestRunWithoutRecursionRoundsQueriesOncePerDomain(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: recursionLimits(0)})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	require.Len(t, engines.calls, 1, "0 轮就只查一次，不把新域名回灌")
	assert.Equal(t, `domain="qq.com"`, engines.calls[0].Query)
	for _, subject := range run.Subjects {
		assert.NotEqual(t, SourceEngineFeedback, subject.Source, "0 轮不该产生回灌种子")
	}
	assert.Contains(t, strings.Join(run.Notes, " | "), "recursion rounds 0")
}

// 开 1 轮时，这一轮资产里冒出来的新根域名会被当成新种子再查一轮；资产按去重键合并，
// 同一个 ip:port 不会因为查了两次就出现两遍。
func TestRunFeedsNewRootDomainsBackAsSeeds(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: recursionLimits(1)})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	queries := make([]string, 0, len(engines.calls))
	for _, call := range engines.calls {
		queries = append(queries, call.Query)
	}
	assert.Contains(t, queries, `domain="qq.com"`, "第一轮照旧查原始种子")
	assert.Contains(t, queries, `domain="other-example.com"`, "新根域名要回灌再查一轮")

	assert.Len(t, run.Assets, 1, "同一个 ip:port 查了两次也只出现一次")
	assert.Contains(t, run.RootDomains, "other-example.com", "回灌域名要进产出")

	fedBack := 0
	for _, subject := range run.Subjects {
		if subject.Source == SourceEngineFeedback {
			fedBack++
			assert.Equal(t, "other-example.com", subject.RootDomain)
			assert.Equal(t, SubjectReady, subject.Status)
		}
	}
	assert.Equal(t, 1, fedBack, "回灌种子要标出来源，让产出一眼看得出哪些是推断来的")
	assert.Contains(t, strings.Join(run.Notes, " | "), "1 new root domain(s) fed back as seeds")
}

// 没有新根域名就不开下一轮：重查一遍已经查过的域名是白烧预算。cdn.qq.com 归一回
// qq.com，那正是已经查过的。
func TestRunStopsRecursionWhenNoNewRootDomainAppears(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: recursionLimits(3)})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "cdn.qq.com", Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	assert.Len(t, engines.calls, 1, "没有新域名就不再开一轮")
	assert.Contains(t, strings.Join(run.Notes, " | "), "1 round(s) run, 0 new root domain(s)")
	assert.Empty(t, run.Uncertain, "没有新域名是正常情况，不是不确定项")
}

// 多轮时每轮只查新域名：第二轮回灌的域名在第三轮不能再被查一遍。
func TestRunRecursionQueriesEachDomainOnce(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: recursionLimits(2)})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"}}

	_, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	seen := map[string]int{}
	for _, call := range engines.calls {
		seen[call.Query]++
	}
	assert.Equal(t, 1, seen[`domain="qq.com"`], "原始种子只查一次")
	assert.Equal(t, 1, seen[`domain="other-example.com"`], "回灌域名也只查一次，不重复烧预算")
	assert.Len(t, seen, 2, "只有这两个域名")
}

// 回灌的域名仍受 MaxRootDomains 约束：多轮扩面不能把域名列表撑到配置上限之外。
func TestRunRecursionRespectsRootDomainCap(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxRecursionRounds = 2
	limits.MaxRootDomains = 1
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxSubjects: 1, MaxEngineSearches: 10}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	assert.LessOrEqual(t, len(run.RootDomains), 1, "回灌域名也要受 MaxRootDomains 约束")
}

// 搜索配额在第一轮就用完了，而第二轮还有新域名可查：这时候不该开第二轮。开了也只是
// 让第一次查询撞上同一个上限，然后把 a.com 写得像"查过了、没答上来"——其实那条查询
// 根本没发出去。
func TestRunStopsRecursionWhenSearchBudgetIsUsedUp(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxRecursionRounds = 3
	limits.MaxEngineSearches = 1
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxSubjects: 1, MaxRootDomains: 8}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	// 每条查询各回各的域名，这样轮次才能一环扣一环地往下走。
	engines.byQuery[`domain="qq.com"`] = []Asset{{IP: "203.0.113.10", Port: 443, Host: "cdn.a-example.com", Source: "fofa"}}
	engines.byQuery[`domain="a-example.com"`] = []Asset{{IP: "203.0.113.11", Port: 443, Host: "cdn.b-example.com", Source: "fofa"}}
	engines.byQuery[`domain="b-example.com"`] = []Asset{{IP: "203.0.113.12", Port: 443, Host: "cdn.c-example.com", Source: "fofa"}}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	assert.Len(t, engines.calls, 1, "配额只有一次，第二轮不该再发查询")
	joined := uncertainText(run.Uncertain, " | ")
	assert.Contains(t, joined, "recursion stopped after round 0: the engine search budget of 1 is used up")
	assert.NotContains(t, joined, `stopped before fofa on domain "a-example.com"`,
		"那条查询没有发出去，不能把它记成一次失败的搜索")

	stage := stageByName(t, run, StageEngines)
	assert.Equal(t, StageCompleted, stage.Status, "第一轮查成了，整次运行不该显示成失败")
	assert.Contains(t, stage.Summary, "1 search(es) answered, 0 failed")
}

// 一次运行里 engines 阶段只有一份汇报，它说的是整次运行，不是最后一轮。每轮都会
// Open/Close 一次，而 Close 写的汇总只覆盖最后一轮的话，前几轮已经查成功的次数就被
// 吃掉了——读的人会以为一次都没成。
func TestRunEnginesTallySurvivesLaterRounds(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxRecursionRounds = 3
	limits.MaxEngineSearches = 2
	service, icpClient, engines, _, _ := newTestService(t, Options{
		Limits: limits.Narrow(Request{MaxSubjects: 1, MaxRootDomains: 8}),
	})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	// 第一次查询就带回两个新根域，第二轮因此有两条查询要发，而配额只够再发一条。
	engines.assets["fofa"] = []Asset{
		{IP: "203.0.113.10", Port: 443, Host: "cdn.a-example.com", Source: "fofa"},
		{IP: "203.0.113.11", Port: 443, Host: "cdn.b-example.com", Source: "fofa"},
	}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	stage := stageByName(t, run, StageEngines)
	assert.Equal(t, StagePartial, stage.Status)
	assert.Contains(t, stage.Summary, "2 search(es) answered, 1 failed",
		"第一轮和第二轮前半段查成功的那两次都要算进整次运行的汇报里")
}

// 回灌只看域名，而引擎在只有 IP 没有主机名时给的是 IP：Shodan 会把 URL 拼成
// scheme://<ip>:<port>，归一之后是 113.10 这种假根域。它查不出任何东西，却会被当成
// 新种子回灌出去、还要占掉一个根域名配额。
func TestRunDoesNotFeedIPShapedRootsBackAsSeeds(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: recursionLimits(2)})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{
		{IP: "203.0.113.10", Port: 443, URL: "https://203.0.113.10:443", Source: "shodan"},
		{IP: "203.0.113.11", Port: 443, Host: "203.0.113.11", Source: "shodan"},
	}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	assert.Len(t, engines.calls, 1, "只有 IP 可回灌时不该再开一轮")
	assert.NotContains(t, run.RootDomains, "113.10", "IP 的末两段不是根域名")
	for _, subject := range run.Subjects {
		assert.NotEqual(t, "113.10", subject.RootDomain, "IP 的末两段不能变成回灌种子")
	}
}

// 两条资产落在同一个新根域上时只回灌一个种子。外部来源那一块不过 engineTargets 的
// 去重，重复的种子会变成重复的第三方查询。
func TestRunFeedsEachNewRootDomainBackOnce(t *testing.T) {
	service, icpClient, engines, _, _ := newTestService(t, Options{Limits: recursionLimits(2)})
	icpClient.pages[1] = icpPage(icp.OutcomeOK, 1, "qq.com")
	engines.assets["fofa"] = []Asset{
		{IP: "203.0.113.10", Port: 443, Host: "cdn.other-example.com", Source: "fofa"},
		{IP: "203.0.113.11", Port: 443, Host: "api.other-example.com", Source: "fofa"},
		{IP: "203.0.113.12", Port: 443, Host: "www.second-example.com", Source: "fofa"},
	}

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}, Engines: []string{"fofa"}})
	require.NoError(t, err)

	fedBack := 0
	for _, subject := range run.Subjects {
		if subject.Source == SourceEngineFeedback {
			fedBack++
		}
	}
	assert.Equal(t, 2, fedBack, "两个新根域各回灌一次，同根域的多条资产不重复占配额")
	assert.Contains(t, strings.Join(run.Notes, " | "), "2 new root domain(s) fed back as seeds")
}
