package skill_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// icpSearcherSpy 记录技能交给客户端的参数，并回一份固定结果。
type icpSearcherSpy struct {
	keyword  string
	types    []string
	page     int
	pageSize int
	calls    int

	result *icp.SearchResult
	err    error
}

func (s *icpSearcherSpy) Search(_ context.Context, keyword string, types []string, page, pageSize int) (*icp.SearchResult, error) {
	s.calls++
	s.keyword = keyword
	s.types = types
	s.page = page
	s.pageSize = pageSize
	return s.result, s.err
}

func newSearchResult() *icp.SearchResult {
	return &icp.SearchResult{
		Search:   "example.com",
		Page:     1,
		PageSize: icp.DefaultPageSize,
		Total:    3,
		Groups: []icp.TypeGroup{
			{Type: "web", Label: "网站备案", Total: 2, Results: []icp.Record{{Domain: "example.com"}, {Domain: "api.example.com"}}},
			{Type: "bweb", Label: "违法违规网站", Results: []icp.Record{}, Error: "验证码识别失败"},
		},
	}
}

func TestICPSkillPassesParamsAndReturnsResult(t *testing.T) {
	spy := &icpSearcherSpy{result: newSearchResult()}

	result, err := skill.NewICPSkill(spy).Execute(context.Background(), map[string]interface{}{
		"search":    "example.com",
		"types":     []interface{}{"web", "bweb"},
		"page":      float64(2),
		"page_size": float64(5),
	})
	require.NoError(t, err)

	assert.Equal(t, "example.com", spy.keyword)
	assert.Equal(t, []string{"web", "bweb"}, spy.types)
	assert.Equal(t, 2, spy.page)
	assert.Equal(t, 5, spy.pageSize)
	assert.Equal(t, newSearchResult(), result)
}

// 只传 search 时，类型交给配置里的 default_type，分页用上游默认值。
func TestICPSkillDefaultsPaging(t *testing.T) {
	spy := &icpSearcherSpy{result: newSearchResult()}

	_, err := skill.NewICPSkill(spy).Execute(context.Background(), map[string]interface{}{"search": "腾讯"})
	require.NoError(t, err)

	assert.Nil(t, spy.types)
	assert.Equal(t, 1, spy.page)
	assert.Equal(t, icp.DefaultPageSize, spy.pageSize)
}

// 关键词是唯一必填项：模型漏了就得有一句能看懂的提示，而不是拿空字符串去查。
func TestICPSkillRequiresSearch(t *testing.T) {
	spy := &icpSearcherSpy{result: newSearchResult()}
	icpSkill := skill.NewICPSkill(spy)

	for _, params := range []map[string]interface{}{
		{},
		{"search": ""},
		{"types": []interface{}{"web"}},
	} {
		_, err := icpSkill.Execute(context.Background(), params)

		var skillErr *skill.SkillError
		require.True(t, errors.As(err, &skillErr))
		assert.Equal(t, "MISSING_PARAMETER", skillErr.Code)
	}
	assert.Zero(t, spy.calls, "缺参数时不应调用上游")
}

// 上游失败的原因（是哪种类型没查到、是不是被验证码拦住）要原样带给调用方，
// 否则模型只会说一句"查询失败"，没法告诉使用者是换个关键词还是稍后重试。
func TestICPSkillSurfacesUpstreamReason(t *testing.T) {
	spy := &icpSearcherSpy{err: errors.New("ICP API returned HTTP 503: service down")}

	_, err := skill.NewICPSkill(spy).Execute(context.Background(), map[string]interface{}{"search": "example.com"})

	var skillErr *skill.SkillError
	require.True(t, errors.As(err, &skillErr))
	assert.Equal(t, "ICP_QUERY_FAILED", skillErr.Code)
	assert.Contains(t, skillErr.Message, "service down")
}

func TestICPSkillWithoutSearcherSaysNotConfigured(t *testing.T) {
	_, err := skill.NewICPSkill(nil).Execute(context.Background(), map[string]interface{}{"search": "example.com"})

	var skillErr *skill.SkillError
	require.True(t, errors.As(err, &skillErr))
	assert.Equal(t, "ICP_QUERY_FAILED", skillErr.Code)
	assert.Contains(t, skillErr.Message, "icp.enabled")
}

// 模型不知道 mapp 是小程序、不知道同一个 search 既能填域名也能填公司名，
// 就会只查 web 一种类型。八种类型和三种关键词形态都要写进工具说明。
func TestICPSkillDescriptionNamesTypesAndKeywordForms(t *testing.T) {
	icpSkill := skill.NewICPSkill(&icpSearcherSpy{})

	for _, queryType := range icp.AllTypes() {
		assert.Contains(t, icpSkill.Description(), string(queryType))
	}
	assert.Contains(t, icpSkill.Description(), "company name")
	assert.Contains(t, icpSkill.Description(), "licence")

	schema := icpSkill.GetSchema()
	assert.Equal(t, "query_icp", schema.Name)
	parameters := make(map[string]skill.ParameterSchema, len(schema.Parameters))
	for _, parameter := range schema.Parameters {
		parameters[parameter.Name] = parameter
	}
	assert.True(t, parameters["search"].Required)
	assert.Equal(t, "array", parameters["types"].Type)
	assert.Equal(t, icp.DefaultPageSize, parameters["page_size"].Default)
	assert.Contains(t, icpSkill.Description(), "grouped", "分组返回要说清楚")
}

// 关键词形态必须写成可执行的样子：模糊简称查不到，完整单位名才能枚举。
func TestICPSkillDescriptionStatesExactKeywordForms(t *testing.T) {
	icpSkill := skill.NewICPSkill(&icpSearcherSpy{})
	description := icpSkill.Description()

	assert.Contains(t, description, "character-exactly", "字符精确匹配要写明")
	assert.Contains(t, description, "paged through", "完整单位名要翻页收集")
	assert.Contains(t, description, "empty_unverified", "空结果的可信度要写进描述")

	var search skill.ParameterSchema
	for _, parameter := range icpSkill.GetSchema().Parameters {
		if parameter.Name == "search" {
			search = parameter
		}
	}
	require.NotEmpty(t, search.Description)
	assert.Contains(t, search.Description, "Complete registered company name")
	assert.Contains(t, search.Description, "深圳市腾讯计算机系统有限公司", "完整单位名要作为正面示例")
	assert.Contains(t, search.Description, "usually returns nothing", "简称查不到要明说")
	assert.NotContains(t, search.Description, "example.com, 腾讯, or", "旧的模糊示例必须删掉")
}

// 上限与 clamp 行为要写在参数说明里，调用方才知道 41–100 会被收敛而不是放大。
func TestICPSkillPageSizeParameterDocumentsCeiling(t *testing.T) {
	icpSkill := skill.NewICPSkill(&icpSearcherSpy{})

	var pageSize skill.ParameterSchema
	for _, parameter := range icpSkill.GetSchema().Parameters {
		if parameter.Name == "page_size" {
			pageSize = parameter
		}
	}
	require.NotEmpty(t, pageSize.Description)
	assert.Contains(t, pageSize.Description, fmt.Sprint(icp.MaxPageSize))
	assert.Contains(t, pageSize.Description, "clamped")
	assert.Contains(t, pageSize.Description, "requested_page_size")
	assert.NotContains(t, pageSize.Description, "maximum 100")
}

// 输出 schema 必须真的声明 outcome 与 requested_page_size，而不是只在描述里提一句。
func TestICPOutputSchemaDeclaresOutcomeAndRequestedPageSize(t *testing.T) {
	descriptor := skill.DescribeSkill(skill.NewICPSkill(&icpSearcherSpy{result: newSearchResult()}))

	var schema map[string]interface{}
	require.NoError(t, json.Unmarshal(descriptor.OutputSchema, &schema))

	required := make([]string, 0, 8)
	for _, item := range schema["required"].([]interface{}) {
		required = append(required, item.(string))
	}
	assert.Contains(t, required, "requested_page_size")

	properties := schema["properties"].(map[string]interface{})
	assert.Contains(t, properties, "requested_page_size")
	assert.Contains(t, properties, "page_size_note")

	groups := properties["groups"].(map[string]interface{})
	items := groups["items"].(map[string]interface{})
	groupRequired := items["required"].([]interface{})
	assert.Contains(t, groupRequired, "outcome")
	groupProperties := items["properties"].(map[string]interface{})
	outcome := groupProperties["outcome"].(map[string]interface{})
	assert.Contains(t, outcome["description"], "empty_unverified")
}
