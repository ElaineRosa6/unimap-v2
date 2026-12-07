package recon

import (
	"context"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- 假企业数据通道 ---------------------------------------------------------

type companyCall struct {
	Kind    string // search 或 fetch
	Keyword string
	EntID   string
	Version string
}

type fakeCompany struct {
	enabled    bool
	searches   map[string]*fengniao.SearchResult
	searchErrs map[string]error
	fetches    map[string]*fengniao.DimensionResult
	fetchErrs  map[string]error
	calls      []companyCall
}

func newFakeCompany() *fakeCompany {
	return &fakeCompany{
		enabled:    true,
		searches:   map[string]*fengniao.SearchResult{},
		searchErrs: map[string]error{},
		fetches:    map[string]*fengniao.DimensionResult{},
		fetchErrs:  map[string]error{},
	}
}

func (f *fakeCompany) IsEnabled() bool { return f.enabled }

func (f *fakeCompany) Search(_ context.Context, keyword string) (*fengniao.SearchResult, error) {
	f.calls = append(f.calls, companyCall{Kind: "search", Keyword: keyword})
	if err := f.searchErrs[keyword]; err != nil {
		return nil, err
	}
	if result, ok := f.searches[keyword]; ok {
		return result, nil
	}
	return &fengniao.SearchResult{Outcome: fengniao.OutcomeNoMatch, Keyword: keyword, Candidates: []fengniao.Candidate{}}, nil
}

func (f *fakeCompany) Fetch(_ context.Context, entid string, dimension fengniao.Dimension) (*fengniao.DimensionResult, error) {
	f.calls = append(f.calls, companyCall{Kind: "fetch", EntID: entid, Version: dimension.Version})
	key := entid + "|" + dimension.Version
	if err := f.fetchErrs[key]; err != nil {
		return nil, err
	}
	if result, ok := f.fetches[key]; ok {
		return result, nil
	}
	return &fengniao.DimensionResult{
		Outcome: fengniao.OutcomeEmpty, Dimension: dimension.Version, DimensionLabel: dimension.Label,
		EntID: entid, Records: []map[string]interface{}{},
	}, nil
}

// searchHits 造一次模糊搜索命中。
func searchHits(keyword string, candidates ...fengniao.Candidate) *fengniao.SearchResult {
	return &fengniao.SearchResult{Outcome: fengniao.OutcomeOK, Keyword: keyword, Candidates: candidates}
}

// dimensionRows 造一个维度的响应。RecordsTruncated 按上游的算法算：总数大于条数就是
// 被截断（一个维度单次最多回 MaxRecordsPerDimension 条）。
func dimensionRows(t *testing.T, version string, outcome fengniao.Outcome, upstreamTotal int, records ...map[string]interface{}) *fengniao.DimensionResult {
	t.Helper()
	dimension, err := fengniao.ParseDimension(version)
	require.NoError(t, err)
	return &fengniao.DimensionResult{
		Outcome: outcome, Dimension: dimension.Version, DimensionLabel: dimension.Label,
		Records: records, RecordCount: len(records), UpstreamTotal: upstreamTotal,
		RecordsTruncated: upstreamTotal > len(records),
	}
}

// newEquityService 装配一个企业数据通道可用的服务。
func newEquityService(t *testing.T, company *fakeCompany, narrow Request) (*Service, *fakeICP) {
	t.Helper()
	service, icpClient, _, _, _ := newTestService(t, Options{
		Company: company,
		Limits:  DefaultLimits().Narrow(narrow),
	})
	return service, icpClient
}

// stageByName 取一个阶段，取不到就判定测试失败。
func stageByName(t *testing.T, run *RunResult, name StageName) Stage {
	t.Helper()
	for _, stage := range run.Stages {
		if stage.Name == name {
			return stage
		}
	}
	t.Fatalf("阶段 %s 不在结果里", name)
	return Stage{}
}

// --- 用例 -------------------------------------------------------------------

// 品牌简称先在企业数据通道里定成完整企业名，再顺着对外投资走一层：关系带层级、持股
// 比例与来源，新发现的公司也进种子。
func TestEquityResolvesBrandKeywordAndWalksOneLevel(t *testing.T) {
	company := newFakeCompany()
	company.searches["腾讯"] = searchHits("腾讯",
		fengniao.Candidate{EntID: "E1", Name: "深圳市腾讯计算机系统有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionInvestment] = dimensionRows(t, dimensionInvestment, fengniao.OutcomeOK, 1,
		map[string]interface{}{"entName": "腾讯云计算（北京）有限责任公司", "funderRatio": "100%"})
	company.fetches["E1|"+dimensionShareholders] = dimensionRows(t, dimensionShareholders, fengniao.OutcomeOK, 0)

	service, _ := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{Keyword: "腾讯"})
	require.NoError(t, err)

	require.Len(t, run.Subjects, 2, "定下来的主体与它的一家被投公司都进种子")
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", run.Subjects[0].UnitName)
	assert.Equal(t, SubjectReady, run.Subjects[0].Status)
	assert.Equal(t, SourceCallerKeyword, run.Subjects[0].Source, "定主体不改来源：调用方给的就是那个简称")
	assert.Contains(t, run.Subjects[0].Reason, "resolved from the brand keyword")

	added := run.Subjects[1]
	assert.Equal(t, 1, added.Index)
	assert.Equal(t, SubjectReady, added.Status)
	assert.Equal(t, SourceFengniao, added.Source)
	assert.Equal(t, RelationInvestment, added.Relation)
	assert.Equal(t, "100%", added.Stake)
	assert.Contains(t, added.SourceRef, "fengniao 对外投资 (B4) of 深圳市腾讯计算机系统有限公司")
	assert.NotNil(t, added.ProvidedAt)
	assert.False(t, added.ProvidedAt.IsZero())

	require.Len(t, run.Equity, 1)
	link := run.Equity[0]
	assert.Equal(t, 2, link.Level)
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", link.Parent)
	assert.Equal(t, "腾讯云计算（北京）有限责任公司", link.Child)
	assert.Equal(t, "腾讯云计算（北京）有限责任公司", link.Company)
	assert.Equal(t, RelationInvestment, link.Relation)
	assert.Equal(t, dimensionInvestment, link.SourceRef)
	assert.Equal(t, "100%", link.Stake)
	assert.True(t, link.SubjectAdded)
	assert.Equal(t, SourceFengniao, link.Source)
	assert.Equal(t, 1, run.EquityCount)

	stage := stageByName(t, run, StageEquity)
	assert.Equal(t, StageCompleted, stage.Status)
	assert.Contains(t, stage.Summary, "1 relationship(s) over 2 company(ies), 1 added as seed(s)")
	require.Len(t, stage.Evidence, 3, "一次搜索 + 两个方向各一次维度查询")
	assert.Equal(t, KindEquityLink, stage.Evidence[0].Kind)
	assert.Equal(t, SourceFengniao, stage.Evidence[0].Source)
	assert.Equal(t, "腾讯", stage.Evidence[0].Query)
	assert.Equal(t, string(fengniao.OutcomeOK), stage.Evidence[0].Outcome)
	assert.Equal(t, 1, stage.Evidence[0].Count)
	assert.Contains(t, stage.Evidence[0].Detail, "company search, 1 candidate(s)")
	assert.Contains(t, stage.Evidence[0].Detail, "the only candidate: 深圳市腾讯计算机系统有限公司 (entid E1)")
	assert.Contains(t, stage.Evidence[1].Detail, "B4 for 深圳市腾讯计算机系统有限公司, entid E1, upstream total 1")
	assert.Contains(t, stage.Evidence[2].Detail, "B2 for 深圳市腾讯计算机系统有限公司, entid E1, upstream total 0")

	assert.Contains(t, strings.Join(stage.Notes, " | "), "1 company(ies) at level 2 were recorded but not expanded")
	assert.False(t, run.Truncated, "走到配置的层数是深度，不是被截断")
}

// 候选不唯一时不替调用方定主体：简称原样留在 needs_resolution，把候选列出来，并说清
// 这不是"没有备案"。定不下来的主体不该进备案枚举。
func TestEquityLeavesAmbiguousKeywordUnresolved(t *testing.T) {
	company := newFakeCompany()
	company.searches["腾讯"] = searchHits("腾讯",
		fengniao.Candidate{EntID: "E1", Name: "深圳市腾讯计算机系统有限公司", MatchType: matchTypeCompanyName},
		fengniao.Candidate{EntID: "E2", Name: "腾讯科技（深圳）有限公司", MatchType: matchTypeCompanyName})

	service, icpClient := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{Keyword: "腾讯"})
	require.NoError(t, err)

	require.Len(t, run.Subjects, 1)
	assert.Equal(t, SubjectNeedsResolution, run.Subjects[0].Status)
	assert.Equal(t, "腾讯", run.Subjects[0].UnitName, "定不下主体就原样留着")
	assert.Empty(t, run.Equity)
	assert.Equal(t, 0, run.EquityCount)
	assert.Empty(t, icpClient.calls, "主体没确认就不该进备案枚举")

	stage := stageByName(t, run, StageEquity)
	assert.Equal(t, StageFailed, stage.Status, "一次都没定下来")
	joined := uncertainText(stage.Uncertain, " | ")
	assert.Contains(t, joined, "did not settle on one subject")
	assert.Contains(t, joined, "深圳市腾讯计算机系统有限公司")
	assert.Contains(t, joined, "腾讯科技（深圳）有限公司")
	assert.Contains(t, joined, "guessing the subject from a short name")
	for _, call := range company.calls {
		assert.Equal(t, "search", call.Kind, "定不下主体就不该去查维度")
	}
}

// 命中类型不是"公司名称"的候选不是主体本身（关键词落在它的关联字段上），直接剔掉，
// 并在说明里把命中字段写出来。
func TestEquityIgnoresCandidatesHitOnRelatedFields(t *testing.T) {
	company := newFakeCompany()
	company.searches["腾讯"] = searchHits("腾讯",
		fengniao.Candidate{EntID: "E1", Name: "深圳市腾讯计算机系统有限公司", MatchType: "股东"})

	service, _ := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{Keyword: "腾讯"})
	require.NoError(t, err)

	assert.Equal(t, SubjectNeedsResolution, run.Subjects[0].Status)
	joined := uncertainText(stageByName(t, run, StageEquity).Uncertain, " | ")
	assert.Contains(t, joined, "深圳市腾讯计算机系统有限公司 [股东]")
}

// 调用方给的是"已确认完整单位名"：近似命中不算数——宁可这次穿透不定主体，也不替调用方
// 改写主体。这次失败不该把调用方给的单位名带走，备案枚举照旧。
func TestEquityRequiresExactNameForCallerSuppliedSeed(t *testing.T) {
	company := newFakeCompany()
	company.searches["阿里巴巴（中国）有限公司"] = searchHits("阿里巴巴（中国）有限公司",
		fengniao.Candidate{EntID: "E3", Name: "阿里巴巴集团控股有限公司", MatchType: matchTypeCompanyName})

	service, icpClient := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"阿里巴巴（中国）有限公司"}})
	require.NoError(t, err)

	stage := stageByName(t, run, StageEquity)
	assert.Equal(t, StageFailed, stage.Status)
	require.Len(t, stage.Evidence, 1)
	assert.Contains(t, stage.Evidence[0].Detail, "exact name match required")
	assert.Contains(t, stage.Evidence[0].Detail, "no candidate accepted")
	assert.Contains(t, uncertainText(stage.Uncertain, " | "), "only an exact match is accepted")
	assert.Empty(t, run.Equity)
	for _, call := range company.calls {
		assert.NotEqual(t, "fetch", call.Kind, "主体没确认就不该查维度")
	}
	require.Len(t, icpClient.calls, 1)
	assert.Equal(t, "阿里巴巴（中国）有限公司", icpClient.calls[0].Keyword)
}

// equity_rounds 调深之后要真的往下走：孙公司记成第 3 层，持股比例跟着。
func TestEquityWalksDeeperWhenRoundsRaised(t *testing.T) {
	company := newFakeCompany()
	company.searches["母公司有限公司"] = searchHits("母公司有限公司",
		fengniao.Candidate{EntID: "E1", Name: "母公司有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionInvestment] = dimensionRows(t, dimensionInvestment, fengniao.OutcomeOK, 1,
		map[string]interface{}{"entName": "子公司有限公司", "funderRatio": "70%"})
	company.searches["子公司有限公司"] = searchHits("子公司有限公司",
		fengniao.Candidate{EntID: "E2", Name: "子公司有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E2|"+dimensionInvestment] = dimensionRows(t, dimensionInvestment, fengniao.OutcomeOK, 1,
		map[string]interface{}{"entName": "孙公司有限公司", "funderRatio": "51%"})

	service, _ := newEquityService(t, company, Request{EquityRounds: 2})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"母公司有限公司"}})
	require.NoError(t, err)

	require.Len(t, run.Equity, 2)
	assert.Equal(t, 2, run.Equity[0].Level)
	assert.Equal(t, "子公司有限公司", run.Equity[0].Child)
	assert.Equal(t, 3, run.Equity[1].Level)
	assert.Equal(t, "子公司有限公司", run.Equity[1].Parent)
	assert.Equal(t, "孙公司有限公司", run.Equity[1].Child)
	assert.Equal(t, "51%", run.Equity[1].Stake)
	assert.True(t, run.Equity[1].SubjectAdded)
	require.Len(t, run.Subjects, 3)
	assert.False(t, run.Truncated)
}

// 树满之后关系照记、公司不再进树，并且要说清是"被上限挡住"，而不是"没有下游"。
func TestEquityStopsAtCompanyCapAndReportsPartial(t *testing.T) {
	company := newFakeCompany()
	company.searches["母公司有限公司"] = searchHits("母公司有限公司",
		fengniao.Candidate{EntID: "E1", Name: "母公司有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionInvestment] = dimensionRows(t, dimensionInvestment, fengniao.OutcomeOK, 3,
		map[string]interface{}{"entName": "子公司甲有限公司", "funderRatio": "60%"},
		map[string]interface{}{"entName": "子公司乙有限公司", "funderRatio": "40%"},
		map[string]interface{}{"entName": "子公司丙有限公司", "funderRatio": "30%"})

	service, _ := newEquityService(t, company, Request{MaxEquityCompanies: 2})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"母公司有限公司"}})
	require.NoError(t, err)

	assert.Equal(t, 3, run.EquityCount, "被上限挡住的边也是上游给的事实，照记")
	assert.Len(t, run.Subjects, 2, "只有一家新公司进了树")
	stage := stageByName(t, run, StageEquity)
	assert.Equal(t, StagePartial, stage.Status)
	joined := uncertainText(stage.Uncertain, " | ")
	assert.Contains(t, joined, "capped at 2 company(ies)")
	assert.Contains(t, joined, "2 row(s) were recorded as relationships but not taken on as seeds")
	assert.True(t, run.Truncated, "树满意味着还有没查的下游")
}

// 上游报了这一行、我们却读不出公司名时，报出这行真实的字段名，把"读不出来"和"没有
// 这家公司"分开。
func TestEquityReportsUnreadableRowsWithTheirFieldNames(t *testing.T) {
	company := newFakeCompany()
	company.searches["母公司有限公司"] = searchHits("母公司有限公司",
		fengniao.Candidate{EntID: "E1", Name: "母公司有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionInvestment] = dimensionRows(t, dimensionInvestment, fengniao.OutcomeOK, 1,
		map[string]interface{}{"invName": "某某实业有限公司", "invRatio": "51%"})

	service, _ := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"母公司有限公司"}})
	require.NoError(t, err)

	assert.Empty(t, run.Equity)
	joined := uncertainText(stageByName(t, run, StageEquity).Uncertain, " | ")
	assert.Contains(t, joined, "1 of the 1 invested companies (对外投资) row(s) for \"母公司有限公司\"")
	assert.Contains(t, joined, "row fields: invName, invRatio", "要报字段名，而不是把数据抄进证据")
	assert.Contains(t, joined, "unknown rather than absent")
	assert.True(t, run.Truncated)
}

// 一个维度单次最多回 5 条、分页参数无效：总数大于条数时这棵树只能说是一个抽样。
func TestEquityReportsTruncatedDimensionListAsSample(t *testing.T) {
	company := newFakeCompany()
	company.searches["母公司有限公司"] = searchHits("母公司有限公司",
		fengniao.Candidate{EntID: "E1", Name: "母公司有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionShareholders] = dimensionRows(t, dimensionShareholders, fengniao.OutcomeOK, 12,
		map[string]interface{}{"shaName": "母公司控股有限公司", "fundedRatio": "60%"})

	service, _ := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"母公司有限公司"}})
	require.NoError(t, err)

	assert.Equal(t, 1, run.EquityCount)
	joined := uncertainText(stageByName(t, run, StageEquity).Uncertain, " | ")
	assert.Contains(t, joined, "returned 1 of the 12 record(s)")
	assert.Contains(t, joined, "at most 5 record(s)")
	assert.True(t, run.Truncated)
}

// 股东行里的自然人照样记成关系，但不拿人名去查企业：那是按名字形态做的判断，必须写在
// 说明里。
func TestEquityKeepsNaturalPersonEdgesWithoutQueryingThem(t *testing.T) {
	company := newFakeCompany()
	company.searches["深圳市腾讯计算机系统有限公司"] = searchHits("深圳市腾讯计算机系统有限公司",
		fengniao.Candidate{EntID: "E1", Name: "深圳市腾讯计算机系统有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionShareholders] = dimensionRows(t, dimensionShareholders, fengniao.OutcomeOK, 1,
		map[string]interface{}{"shaName": "马化腾", "fundedRatio": "54.29%"})

	service, _ := newEquityService(t, company, Request{})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"深圳市腾讯计算机系统有限公司"}})
	require.NoError(t, err)

	require.Len(t, run.Equity, 1)
	link := run.Equity[0]
	assert.Equal(t, "马化腾", link.Parent, "持股方写在母的一边")
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", link.Child)
	assert.Equal(t, RelationShareholder, link.Relation)
	assert.Equal(t, "54.29%", link.Stake)
	assert.False(t, link.SubjectAdded)
	assert.Len(t, run.Subjects, 1, "自然人不会被加成种子")
	for _, call := range company.calls {
		assert.NotEqual(t, "马化腾", call.Keyword)
	}
	joined := strings.Join(stageByName(t, run, StageEquity).Notes, " | ")
	assert.Contains(t, joined, "1 row(s) named something that does not look like a registered organisation")
	assert.False(t, run.Truncated, "不查自然人不是漏了数据")
}

// 凭据被拒之后再问一遍还是同样的结果：整条穿透链停下，并说明还有几家公司没展开。
func TestEquityStopsWalkOnCredentialFailure(t *testing.T) {
	company := newFakeCompany()
	company.searches["母公司有限公司"] = searchHits("母公司有限公司",
		fengniao.Candidate{EntID: "E1", Name: "母公司有限公司", MatchType: matchTypeCompanyName})
	company.fetches["E1|"+dimensionInvestment] = dimensionRows(t, dimensionInvestment, fengniao.OutcomeOK, 2,
		map[string]interface{}{"entName": "子公司甲有限公司", "funderRatio": "60%"},
		map[string]interface{}{"entName": "子公司乙有限公司", "funderRatio": "40%"})
	for _, name := range []string{"子公司甲有限公司", "子公司乙有限公司"} {
		company.searches[name] = searchHits(name,
			fengniao.Candidate{EntID: "E-" + name, Name: name, MatchType: matchTypeCompanyName})
	}
	company.fetchErrs["E-子公司甲有限公司|"+dimensionInvestment] = &fengniao.UpstreamError{
		Outcome: fengniao.OutcomeAuthError, Reason: "fengniao rejected the api key (code 9999)",
	}

	service, _ := newEquityService(t, company, Request{EquityRounds: 2})
	run, err := service.Run(context.Background(), Request{UnitNames: []string{"母公司有限公司"}})
	require.NoError(t, err)

	stage := stageByName(t, run, StageEquity)
	joined := uncertainText(stage.Uncertain, " | ")
	assert.Contains(t, joined, "credential or quota failure")
	assert.Contains(t, joined, "子公司乙有限公司")
	assert.Contains(t, joined, "1 company(ies) that were already in the tree were not expanded")
	assert.Contains(t, joined, "unknown rather than absent")

	outcomes := make([]string, 0, len(stage.Evidence))
	for _, evidence := range stage.Evidence {
		outcomes = append(outcomes, evidence.Outcome)
	}
	assert.Contains(t, outcomes, string(fengniao.OutcomeAuthError))
	assert.True(t, run.Truncated)

	for _, call := range company.calls {
		assert.NotEqual(t, "E-子公司乙有限公司", call.EntID, "凭据失败后不该再花第二笔")
		if call.EntID == "E-子公司甲有限公司" {
			assert.Equal(t, dimensionInvestment, call.Version, "同一个主体也不必再问另一个方向")
		}
	}
}

// 只有域名的种子进不了这棵树：企业数据通道是按企业名查的。
func TestEquityNotesDomainOnlySeeds(t *testing.T) {
	company := newFakeCompany()
	service, _ := newEquityService(t, company, Request{})

	run, err := service.Run(context.Background(), Request{RootDomains: []string{"qq.com"}})
	require.NoError(t, err)

	assert.Contains(t, strings.Join(stageByName(t, run, StageEquity).Notes, " | "), "1 seed(s) carry only a root domain")
	assert.Empty(t, run.Equity)
	for _, call := range company.calls {
		assert.NotEqual(t, "search", call.Kind, "域名没法拿去问企业数据通道")
	}
}
