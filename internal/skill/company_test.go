package skill_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// companyQuerierSpy 记录技能交给客户端的解析输入：技能本身不该再拼一遍消歧逻辑。
type companyQuerierSpy struct {
	result        *fengniao.QueryResult
	profileResult *fengniao.QueryResult
	err           error
	last          fengniao.QueryRequest
	lastProfile   fengniao.ProfileRequest
	queryCalls    int
	profileCalls  int
}

func (s *companyQuerierSpy) Query(_ context.Context, request fengniao.QueryRequest) (*fengniao.QueryResult, error) {
	s.queryCalls++
	s.last = request
	if s.err != nil {
		return nil, s.err
	}
	return s.result, nil
}

func (s *companyQuerierSpy) QueryProfile(_ context.Context, request fengniao.ProfileRequest) (*fengniao.QueryResult, error) {
	s.profileCalls++
	s.lastProfile = request
	if s.err != nil {
		return nil, s.err
	}
	return s.profileResult, nil
}

// newCompanyResult 是一份实测形态的 B1 结果：单对象被归一成一条记录。
func newCompanyResult() *fengniao.QueryResult {
	return &fengniao.QueryResult{
		Outcome:        fengniao.OutcomeOK,
		Dimension:      "B1",
		DimensionLabel: "企业基本信息",
		Group:          "basic",
		Keyword:        "腾讯云计算（北京）有限责任公司",
		EntID:          "757HLcSHedY",
		CompanyName:    "腾讯云计算（北京）有限责任公司",
		Records: []map[string]interface{}{{
			"entName":    "腾讯云计算（北京）有限责任公司",
			"uniscid":    "911101085636549482",
			"personName": "李强",
			"regConcat":  "104250万元人民币",
		}},
		RecordCount:   1,
		UpstreamTotal: 0,
		KeyID:         "fengniao#natural",
	}
}

// newAmbiguousCompanyResult 是简称命中多家时的形态：没有主体、没有记录，只有候选。
func newAmbiguousCompanyResult() *fengniao.QueryResult {
	return &fengniao.QueryResult{
		Outcome:        fengniao.OutcomeAmbiguous,
		Dimension:      "B1",
		DimensionLabel: "企业基本信息",
		Group:          "basic",
		Keyword:        "腾讯",
		Records:        []map[string]interface{}{},
		Candidates: []fengniao.Candidate{
			{EntID: "757HLcSHedY", Name: "腾讯云计算（北京）有限责任公司", Status: "在营", DataType: "company_basic"},
			{EntID: "nU5oY6rkTjj", Name: "深圳市腾讯网域计算机网络有限公司", Status: "在营", DataType: "company_basic"},
		},
		KeyID: "fengniao#0",
	}
}

// newEmptyCompanyResult 是"上游答了但这个维度没有记录"的形态：有主体，没有记录。
func newEmptyCompanyResult() *fengniao.QueryResult {
	return &fengniao.QueryResult{
		Outcome:        fengniao.OutcomeEmpty,
		Dimension:      "B2",
		DimensionLabel: "企业股东信息",
		Group:          "basic",
		EntID:          "757HLcSHedY",
		CompanyName:    "三人行传媒集团股份有限公司",
		Records:        []map[string]interface{}{},
		KeyID:          "fengniao#0",
	}
}

func skillErrorCode(t *testing.T, err error) string {
	t.Helper()
	var skillErr *skill.SkillError
	require.True(t, errors.As(err, &skillErr), "错误应是 SkillError，实际 %v", err)
	return skillErr.Code
}

// newDueDiligenceCompanyResult 是尽调方案的形态：没有单维度记录，逐维度结果在
// dimensions 里，失败的维度单列。
func newDueDiligenceCompanyResult() *fengniao.QueryResult {
	return &fengniao.QueryResult{
		Outcome:        fengniao.OutcomeOK,
		Dimension:      fengniao.ProfileDueDiligence,
		DimensionLabel: "企业尽调（先工商后风险的 11 个维度）",
		Group:          "profile",
		Keyword:        "腾讯云计算（北京）有限责任公司",
		EntID:          "757HLcSHedY",
		CompanyName:    "腾讯云计算（北京）有限责任公司",
		Records:        []map[string]interface{}{},
		Dimensions: []fengniao.DimensionResult{
			{
				Outcome: fengniao.OutcomeOK, Dimension: "B1", DimensionLabel: "企业基本信息", Group: "basic",
				EntID: "757HLcSHedY", Records: []map[string]interface{}{{"entName": "腾讯云计算（北京）有限责任公司"}},
				RecordCount: 1,
			},
			{Outcome: fengniao.OutcomeEmpty, Dimension: "B2", DimensionLabel: "企业股东信息", Group: "basic", EntID: "757HLcSHedY", Records: []map[string]interface{}{}},
		},
		Failures: []fengniao.DimensionFailure{
			{Dimension: "D2", DimensionLabel: "严重违法", Outcome: fengniao.OutcomeUpstreamError, Reason: "boom"},
		},
		KeyID: "fengniao#0",
	}
}

func TestCompanySkillParameterGuards(t *testing.T) {
	cases := []struct {
		name string
		// 用接口类型存桩：typed nil 指针对接口来说不是 nil，技能就查不出"没装配"。
		querier  skill.CompanyQuerier
		params   map[string]interface{}
		wantCode string
	}{
		{
			name:     "缺维度",
			querier:  &companyQuerierSpy{result: newCompanyResult()},
			params:   map[string]interface{}{"company": "腾讯"},
			wantCode: "MISSING_PARAMETER",
		},
		{
			name:     "维度不存在",
			querier:  &companyQuerierSpy{result: newCompanyResult()},
			params:   map[string]interface{}{"company": "腾讯", "dimension": "Z9"},
			wantCode: "COMPANY_QUERY_FAILED",
		},
		{
			name:     "既没给企业名也没给 entid",
			querier:  &companyQuerierSpy{result: newCompanyResult()},
			params:   map[string]interface{}{"dimension": "B1"},
			wantCode: "MISSING_PARAMETER",
		},
		{
			name:     "客户端没装配",
			querier:  nil,
			params:   map[string]interface{}{"company": "腾讯", "dimension": "B1"},
			wantCode: "COMPANY_QUERY_FAILED",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var target skill.Skill = skill.NewCompanySkill(testCase.querier)
			_, err := target.Execute(context.Background(), testCase.params)
			require.Error(t, err)
			assert.Equal(t, testCase.wantCode, skillErrorCode(t, err))
		})
	}
}

func TestCompanySkillPassesResolutionInputsThrough(t *testing.T) {
	spy := &companyQuerierSpy{result: newCompanyResult()}
	target := skill.NewCompanySkill(spy)

	// 维度可以用工具 id 写，技能要把它归一成版本号再交给客户端。
	result, err := target.Execute(context.Background(), map[string]interface{}{
		"company":   "腾讯云计算（北京）有限责任公司",
		"dimension": "biz_basic_info",
	})
	require.NoError(t, err)
	assert.Equal(t, "B1", spy.last.Dimension.Version)
	assert.Equal(t, "腾讯云计算（北京）有限责任公司", spy.last.Keyword)
	assert.Empty(t, spy.last.EntID, "没有 entid 时不该编一个出来")
	assert.Equal(t, newCompanyResult(), result, "技能应原样返回客户端的结果，不重新整形")

	// 给了 entid 就照传，让客户端跳过主体搜索。
	_, err = target.Execute(context.Background(), map[string]interface{}{
		"entid":     "757HLcSHedY",
		"dimension": "B2",
	})
	require.NoError(t, err)
	assert.Equal(t, "757HLcSHedY", spy.last.EntID)
	assert.Equal(t, "B2", spy.last.Dimension.Version)
	assert.Empty(t, spy.last.Keyword)
}

func TestCompanySkillKeepsUpstreamReason(t *testing.T) {
	upstream := &fengniao.UpstreamError{Outcome: fengniao.OutcomeQuotaExhausted, Reason: "fengniao daily quota is exhausted (code 9999): 访问已达上限"}
	target := skill.NewCompanySkill(&companyQuerierSpy{err: upstream})

	_, err := target.Execute(context.Background(), map[string]interface{}{"company": "腾讯", "dimension": "B1"})
	require.Error(t, err)
	assert.Equal(t, "COMPANY_QUERY_FAILED", skillErrorCode(t, err))
	assert.Contains(t, err.Error(), "访问已达上限", "上游原文必须保留，否则调用方不知道是额度问题")
	// 这里刻意不要求 errors.Is 能穿到上游错误：技能层的错误是给人看的消息，
	// 与 ErrICPQueryFailed 一样只保留原文，不承担包装语义（要看判定用 OutcomeOf）。
	assert.Equal(t, fengniao.OutcomeQuotaExhausted, fengniao.OutcomeOf(upstream))
}

// 输出契约必须写清"简称会命中多家、必须先定主体"和"关键词要中文"，否则模型会
// 拿简称直接查，然后把别人家的数据当成本次目标。
func TestCompanySkillSchemaDocumentsDisambiguation(t *testing.T) {
	schema := skill.NewCompanySkill(&companyQuerierSpy{result: newCompanyResult()}).GetSchema()

	assert.Equal(t, "query_company", schema.Name)
	require.Len(t, schema.RequiredAlternatives, 2, "必须声明 company 或 entid 二选一")
	assert.Contains(t, schema.Description, "ambiguous")
	assert.Contains(t, schema.Description, "Chinese")

	dimensions := map[string]bool{}
	for _, parameter := range schema.Parameters {
		if parameter.Name == "dimension" {
			dimensions["required"] = parameter.Required
			for _, version := range fengniao.DimensionVersions() {
				assert.Contains(t, parameter.Description, version, "维度说明要覆盖 %s", version)
			}
			assert.Contains(t, parameter.Description, fengniao.ProfileDueDiligence, "维度参数要说明尽调方案")
		}
	}
	assert.True(t, dimensions["required"], "dimension 是必填")

	outcome, ok := schema.Returns.Properties["outcome"].(map[string]interface{})
	require.True(t, ok, "返回契约必须声明 outcome")
	values, ok := outcome["enum"].([]string)
	require.True(t, ok, "outcome 应是枚举")
	assert.ElementsMatch(t, []string{"ok", "empty", "no_match", "ambiguous"}, values)
	assert.True(t, strings.Contains(schema.Returns.Description, "records"), "返回说明要讲清记录字段来自上游")
}

// 尽调是"一次查多个维度"，必须走到方案查询：否则模型得自己循环十一个维度，
// 或者把 due_diligence 当成一个不存在的维度号直接报错。
func TestCompanySkillRoutesDueDiligenceToProfileQuery(t *testing.T) {
	spy := &companyQuerierSpy{profileResult: newDueDiligenceCompanyResult()}
	target := skill.NewCompanySkill(spy)

	result, err := target.Execute(context.Background(), map[string]interface{}{
		"company":   "腾讯云计算（北京）有限责任公司",
		"dimension": "尽调",
	})
	require.NoError(t, err)

	assert.Equal(t, 1, spy.profileCalls)
	assert.Zero(t, spy.queryCalls, "尽调不该走单维度查询")
	assert.Equal(t, fengniao.ProfileDueDiligence, spy.lastProfile.Profile.ID)
	assert.Equal(t, "腾讯云计算（北京）有限责任公司", spy.lastProfile.Keyword)
	assert.Equal(t, spy.profileResult, result.(*fengniao.QueryResult))
}
