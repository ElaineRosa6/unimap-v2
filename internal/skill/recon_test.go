package skill_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reconRunnerSpy 记录技能交给实体扩展服务的请求，并回一份固定结果。
type reconRunnerSpy struct {
	request recon.Request
	calls   int
	result  *recon.RunResult
	err     error
}

func (r *reconRunnerSpy) Run(_ context.Context, request recon.Request) (*recon.RunResult, error) {
	r.calls++
	r.request = request
	return r.result, r.err
}

// newReconRunResult 是一份形态完整的运行结果：每个阶段都带证据、关联带置信度、
// 预算里 limits/used/kinds/truncated 都在，uncertain 里留着一条"限流造成的空
// 结果"。output_contract_test 用它验证声明的 schema 与真实返回值对齐。
func newReconRunResult() *recon.RunResult {
	started := time.Date(2026, 9, 20, 2, 0, 0, 0, time.UTC)
	return &recon.RunResult{
		RunID:      "20260920T020000Z-0001",
		StartedAt:  started,
		FinishedAt: started.Add(4 * time.Second),
		Subjects: []recon.Subject{
			{
				SubjectInput: recon.SubjectInput{
					UnitName:   "深圳市腾讯计算机系统有限公司",
					RootDomain: "qq.com",
					Source:     recon.SourceICP,
				},
				Index:  0,
				Status: recon.SubjectReady,
			},
			{
				SubjectInput: recon.SubjectInput{UnitName: "腾讯", Source: recon.SourceCallerKeyword},
				Index:        1,
				Status:       recon.SubjectNeedsResolution,
				Reason:       "only a brand name was given: the filing upstream matches character-exactly",
			},
		},
		Equity: []recon.EquityLink{{
			Level: 2, Parent: "深圳市腾讯计算机系统有限公司", Child: "腾讯云计算（北京）有限责任公司",
			Company: "腾讯云计算（北京）有限责任公司", Relation: recon.RelationInvestment,
			SourceRef: "B4", Stake: "100%", SubjectAdded: true, Source: recon.SourceFengniao,
		}},
		EquityCount: 1,
		RootDomains: []string{"qq.com"},
		Assets: []recon.Asset{
			{
				Key: "203.0.113.10:443", IP: "203.0.113.10", Port: 443, Protocol: "https",
				Host: "www.qq.com", Title: "腾讯首页", Source: "fofa",
				Sources: []string{"fofa", "hunter"}, Icon: "icon-hash-1", Cert: "cert-fingerprint-1",
			},
			{
				Key: "203.0.113.11:443", IP: "203.0.113.11", Port: 443, Protocol: "https",
				Host: "cdn.qq.com", Title: "腾讯首页", Source: "hunter",
				Sources: []string{"hunter"}, Icon: "icon-hash-1",
			},
		},
		AssetCount: 2,
		DedupeRate: 0.5,
		Relations: []recon.Relation{{
			Kind: recon.RelationSameIconHash, From: "203.0.113.10:443", To: "203.0.113.11:443",
			Confidence: 0.35, Basis: "shared icon fingerprint icon-hash-1", Caveat: recon.RelationCaveat,
		}},
		Stages: []recon.Stage{
			{
				Name: recon.StageInput, Status: recon.StageCompleted,
				StartedAt: started, FinishedAt: started.Add(time.Second),
				Summary: "2 seed(s), 1 queryable",
				Evidence: []recon.Evidence{{
					Stage: recon.StageInput, Kind: recon.KindSubjectInput, Source: recon.SourceICP,
					Query: "qq.com", At: started, Outcome: string(recon.SubjectReady), Count: 1,
				}},
				Uncertain: []recon.Uncertainty{{Kind: recon.UncertainOther, Detail: "subject \"腾讯\" was not queried: only a brand name was given"}},
			},
			{
				Name: recon.StageEquity, Status: recon.StageCompleted,
				StartedAt: started, FinishedAt: started.Add(time.Second),
				Summary: "1 relationship(s) over 2 company(ies), 1 added as seed(s)",
				Evidence: []recon.Evidence{{
					Stage: recon.StageEquity, Kind: recon.KindEquityLink, Source: recon.SourceFengniao,
					Query: "腾讯", At: started, Outcome: "ok", Count: 1,
					Detail: "company search, 1 candidate(s), the only candidate: 深圳市腾讯计算机系统有限公司 (entid E1)",
				}},
				Notes: []string{"1 company(ies) at level 2 were recorded but not expanded"},
			},
			{
				Name: recon.StageICP, Status: recon.StagePartial,
				StartedAt: started, FinishedAt: started.Add(2 * time.Second),
				Summary: "1 of 2 pages answered",
				Evidence: []recon.Evidence{{
					Stage: recon.StageICP, Kind: recon.KindICPFiling, Source: recon.SourceICP,
					Query: "深圳市腾讯计算机系统有限公司", At: started, Outcome: "rate_limited", Count: 0,
				}},
				Uncertain: []recon.Uncertainty{{Kind: recon.UncertainUnverifiedEmpty, Detail: "page 2 came back empty after a rate limit: the filing set is unknown, not absent"}},
			},
			{
				Name: recon.StageDNS, Status: recon.StageSkipped,
				StartedAt: started, FinishedAt: started,
				Summary: "no resolver is configured", Evidence: []recon.Evidence{},
			},
			{
				Name: recon.StageExternal, Status: recon.StageSkipped,
				StartedAt: started, FinishedAt: started,
				Summary: "external sources were not enabled for this run", Evidence: []recon.Evidence{},
				Notes: []string{"crt.sh is off by default and was not called"},
			},
			{
				Name: recon.StageCorrelate, Status: recon.StageCompleted,
				StartedAt: started, FinishedAt: started.Add(4 * time.Second),
				Summary: "1 relation inferred from 2 assets",
				Evidence: []recon.Evidence{{
					Stage: recon.StageCorrelate, Kind: recon.KindRelationInference, Source: "correlate",
					At: started, Outcome: "inferred", Count: 1,
				}},
			},
		},
		Budget: recon.BudgetUsage{
			Limits:    recon.DefaultLimits(),
			Used:      map[string]int{recon.BudgetHTTPRequests: 6},
			Kinds:     []string{recon.BudgetHTTPRequests},
			Truncated: false,
		},
		Uncertain: []recon.Uncertainty{{Stage: recon.StageICP, Kind: recon.UncertainUnverifiedEmpty, Detail: "page 2 came back empty after a rate limit, so the filing set is unknown"}},
		Truncated: false,
		Notes:     []string{"de-duplication kept 2 of 4 reported assets", "recursion rounds: 0"},
		Caveat:    recon.RunCaveat,
	}
}

func TestReconSkillMovesParametersIntoTheRequest(t *testing.T) {
	runner := &reconRunnerSpy{result: newReconRunResult()}
	expand := skill.NewReconSkill(runner)

	result, err := expand.Execute(context.Background(), map[string]interface{}{
		"unit_names":               []interface{}{"深圳市腾讯计算机系统有限公司"},
		"root_domains":             []interface{}{"qq.com", "tencent.com"},
		"subjects":                 []interface{}{map[string]interface{}{"unit_name": "腾讯云计算（北京）有限责任公司", "relation": "控股", "stake": "51%"}},
		"subject_list":             "unit_name,root_domain\n样例公司,example.com\n",
		"subject_list_format":      "csv",
		"keyword":                  "腾讯",
		"engines":                  []interface{}{"fofa", "hunter"},
		"include_external_sources": true,
		"max_subjects":             float64(1),
		"max_root_domains":         float64(2),
		"max_engine_searches":      float64(3),
		"max_assets":               float64(4),
		"max_http_requests":        float64(5),
		"equity_rounds":            float64(2),
		"max_equity_companies":     float64(3),
		"deadline_seconds":         float64(60),
	})
	require.NoError(t, err)
	assert.Equal(t, runner.result, result, "技能必须原样返回执行器的结果，不另造形状")
	require.Equal(t, 1, runner.calls)

	request := runner.request
	assert.Equal(t, []string{"深圳市腾讯计算机系统有限公司"}, request.UnitNames)
	assert.Equal(t, []string{"qq.com", "tencent.com"}, request.RootDomains)
	require.Len(t, request.Subjects, 1)
	assert.Equal(t, "腾讯云计算（北京）有限责任公司", request.Subjects[0].UnitName)
	assert.Equal(t, "51%", request.Subjects[0].Stake, "外部名单里的持股比例原值必须原样搬运")
	assert.Contains(t, request.SubjectList, "样例公司")
	assert.Equal(t, "csv", request.SubjectListFormat)
	assert.Equal(t, "腾讯", request.Keyword)
	assert.Equal(t, []string{"fofa", "hunter"}, request.Engines)
	assert.True(t, request.IncludeExternalSources)
	assert.Equal(t, 1, request.MaxSubjects)
	assert.Equal(t, 2, request.MaxRootDomains)
	assert.Equal(t, 3, request.MaxEngineSearches)
	assert.Equal(t, 4, request.MaxAssets)
	assert.Equal(t, 5, request.MaxHTTPRequests)
	assert.Equal(t, 2, request.EquityRounds)
	assert.Equal(t, 3, request.MaxEquityCompanies)
	assert.Equal(t, 60, request.DeadlineSeconds)
}

func TestReconSkillRequiresASeed(t *testing.T) {
	runner := &reconRunnerSpy{result: newReconRunResult()}
	expand := skill.NewReconSkill(runner)

	// 上限参数不是种子：只给上限不发请求，也不该被当成一次可执行的扩展。
	_, err := expand.Execute(context.Background(), map[string]interface{}{"max_assets": float64(1)})

	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "MISSING_PARAMETER", skillErr.Code)
	assert.Equal(t, 0, runner.calls, "缺种子时一个上游请求都不该发")
}

func TestReconSkillMapsRunnerFailureToInvalidParameter(t *testing.T) {
	runner := &reconRunnerSpy{err: errors.New("subject list is not a JSON array of objects")}
	expand := skill.NewReconSkill(runner)

	_, err := expand.Execute(context.Background(), map[string]interface{}{"subject_list": "unit_name\n"})

	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "INVALID_PARAMETER", skillErr.Code)
	assert.Contains(t, skillErr.Message, "subject list")
}

func TestReconSkillWithoutARunnerReportsUnavailable(t *testing.T) {
	expand := skill.NewReconSkill(nil)

	_, err := expand.Execute(context.Background(), map[string]interface{}{"root_domains": []interface{}{"qq.com"}})

	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "RECON_UNAVAILABLE", skillErr.Code)
}

// 外部来源开关与种子列表都会以 JSON 形态进来，但 MCP 客户端与手写调用可能给字符串
// 布尔值；两种形态都要解释一致，否则"没打开"与"打不开"会混成一种结果。
func TestReconSkillReadsBooleanAndTextParameters(t *testing.T) {
	for _, testCase := range []struct {
		value string
		want  bool
	}{
		{"true", true}, {"yes", true}, {"1", true},
		{"false", false}, {"no", false}, {"0", false},
	} {
		t.Run(testCase.value, func(t *testing.T) {
			runner := &reconRunnerSpy{result: newReconRunResult()}
			expand := skill.NewReconSkill(runner)

			_, err := expand.Execute(context.Background(), map[string]interface{}{
				"root_domains":             []interface{}{"qq.com"},
				"include_external_sources": testCase.value,
			})

			require.NoError(t, err)
			assert.Equal(t, testCase.want, runner.request.IncludeExternalSources)
		})
	}

	runner := &reconRunnerSpy{result: newReconRunResult()}
	expand := skill.NewReconSkill(runner)
	_, err := expand.Execute(context.Background(), map[string]interface{}{
		"subject_list": "unit_name,root_domain\n样例公司,example.com\n",
	})
	require.NoError(t, err)
	assert.False(t, runner.request.IncludeExternalSources, "没给开关时外部来源保持关闭")
	assert.Contains(t, runner.request.SubjectList, "样例公司", "名单文本原样搬运，解析留给服务层")
}

func TestReconSkillHonoursACancelledContext(t *testing.T) {
	runner := &reconRunnerSpy{result: newReconRunResult()}
	expand := skill.NewReconSkill(runner)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := expand.Execute(ctx, map[string]interface{}{"root_domains": []interface{}{"qq.com"}})

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 0, runner.calls)
}
