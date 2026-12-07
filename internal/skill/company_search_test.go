package skill_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// searchPageContent 是一份搜索结果的页面文本，整页没有换行——Chrome MCP 的
// chrome_get_web_content 取回来的 textContent 就是这个形态。一条记录 = 单位名 + 状态 +
// 法定代表人/注册资本/...，末尾还混了一个不是公司的品牌条目。
const searchPageContent = `传胜供应链管理（上海）有限公司 开业 法定代表人：黄多多 注册资本：1,000万(元) 成立时间：2019-03-12 电话：021-63360000 邮箱：abc@yumchina.com 地址：上海市浦东新区世纪大道100号 传胜供应链（北京）有限公司 存续 法定代表人：黄多多 邮箱：bj@yumchina.com 地址：北京市朝阳区建国路1号 传胜供应链 项目`

// searchPageWithoutEntries 是渲染成功但一条企业记录都没有的页面。它用来锁住"空名单
// 仍然是一个合法的返回形态，而不是错误"这条契约。
const searchPageWithoutEntries = `<html><body><div>暂无相关结果</div></body></html>`

const searchPageURL = "https://aiqicha.baidu.com/s?q=%E4%BC%A0%E8%83%9C%E4%BE%9B%E5%BA%94%E9%93%BE&t=0"

func TestCompanySearchSkillParsesCapturedSearchPage(t *testing.T) {
	// Act
	result, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
		"url":     searchPageURL,
		"content": searchPageContent,
	})

	// Assert
	require.NoError(t, err)
	encoded, err := marshalToMap(t, result)
	require.NoError(t, err)
	assert.Equal(t, "ok", encoded["outcome"])
	assert.Equal(t, "rendered_text", encoded["captured_from"])
	assert.Equal(t, "传胜供应链", encoded["keyword"], "关键词从搜索页地址的 q 参数里读")
	assert.Equal(t, searchPageURL, encoded["source_url"])

	hits, ok := encoded["hits"].([]interface{})
	require.True(t, ok, "hits 必须是数组")
	require.Len(t, hits, 2)
	first, ok := hits[0].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "传胜供应链管理（上海）有限公司", first["name"])
	assert.Equal(t, "开业", first["status"])
	assert.Equal(t, "1,000万(元)", first["reg_capital"], "值照抄页面，含它自己的单位")
	assert.Equal(t, "上海市浦东新区世纪大道100号", first["address"])

	caveats, ok := encoded["caveats"].([]interface{})
	require.True(t, ok)
	assert.NotEmpty(t, caveats, "名单必须带着不确定性声明一起回去")
	assert.NotEmpty(t, encoded["next_step"])
}

// TestCompanySearchSkillShapesSubjectsForExpandEntity 说明这个工具的主要用途：它交出来
// 的 subjects[] 要能直接喂给 expand_entity，字段名与来源都对得上。
func TestCompanySearchSkillShapesSubjectsForExpandEntity(t *testing.T) {
	// Act
	result, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
		"url":     searchPageURL,
		"content": searchPageContent,
	})

	// Assert
	require.NoError(t, err)
	encoded, err := marshalToMap(t, result)
	require.NoError(t, err)

	subjects, ok := encoded["subjects"].([]interface{})
	require.True(t, ok, "subjects 必须是数组")
	require.Len(t, subjects, 2)
	first, ok := subjects[0].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "传胜供应链管理（上海）有限公司", first["unit_name"], "单位名一个字都不动：上游是字符精确匹配")
	assert.Equal(t, "brand_search", first["relation"], "按品牌词搜出来的是候选，不能写成股东或控股")
	assert.Equal(t, "external_list", first["source"], "这份名单不是本服务产出的")
	assert.Equal(t, searchPageURL, first["source_ref"], "每条种子都要能回到那一页")
	assert.NotEmpty(t, first["provided_at"])
}

func TestCompanySearchSkillDropsEntriesThatAreNotCompanies(t *testing.T) {
	// Act
	result, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
		"url":     searchPageURL,
		"content": searchPageContent,
	})

	// Assert
	require.NoError(t, err)
	encoded, err := marshalToMap(t, result)
	require.NoError(t, err)
	names := make([]string, 0, 4)
	for _, item := range encoded["subjects"].([]interface{}) {
		subject, ok := item.(map[string]interface{})
		require.True(t, ok)
		names = append(names, subject["unit_name"].(string))
	}
	assert.NotContains(t, names, "传胜供应链", "品牌条目不是能查备案的主体，不能变成种子")
}

func TestCompanySearchSkillTreatsPageWithoutEntriesAsUncertainty(t *testing.T) {
	// Act：页面渲染出来了，但里面没有一条企业记录
	result, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
		"url":     searchPageURL,
		"content": "<html><body><div>暂无相关结果</div></body></html>",
	})

	// Assert
	require.NoError(t, err, "空结果是不确定，不是故障")
	encoded, err := marshalToMap(t, result)
	require.NoError(t, err)
	assert.Equal(t, "no_entries", encoded["outcome"])
	assert.Empty(t, encoded["hits"])
	assert.Empty(t, encoded["subjects"], "一条都没认出来时不要凭空造种子")
}

// TestCompanySearchSkillReportsCaptchaAsParseFailure 说明被安全验证拦住不是"没有匹配"：
// 它必须是一次失败，并且说清下一步怎么做。
func TestCompanySearchSkillReportsCaptchaAsParseFailure(t *testing.T) {
	// Act
	_, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
		"url":     searchPageURL,
		"content": `<html><body><div>百度安全验证</div></body></html>`,
	})

	// Assert
	require.Error(t, err)
	assert.Equal(t, "COMPANY_SEARCH_FAILED", skillErrorCode(t, err))
	assert.Contains(t, err.Error(), "anti_bot", "判定要跟着错误一起回去")
	assert.Contains(t, err.Error(), "Chrome MCP", "要说清下一步该怎么做")
}

func TestCompanySearchSkillRejectsAnythingButSearchPages(t *testing.T) {
	cases := map[string]string{
		"详情页":  "https://aiqicha.baidu.com/company_detail_66737550276977",
		"别的站点": "https://example.com/s?q=tencent",
		"缺关键词": "https://aiqicha.baidu.com/s?t=0",
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
				"url":     target,
				"content": searchPageContent,
			})

			// Assert
			require.Error(t, err)
			assert.Equal(t, "INVALID_PARAMETER", skillErrorCode(t, err), "地址不合规是调用方改一下就成的事")
		})
	}
}

func TestCompanySearchSkillNeedsURLAndContent(t *testing.T) {
	// Act：没有地址就说不出名单是从哪来的，没有内容就没有名单
	_, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{})
	require.Error(t, err)
	assert.Equal(t, "MISSING_PARAMETER", skillErrorCode(t, err))
	assert.Contains(t, err.Error(), "url")

	_, err = skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{"url": searchPageURL})
	require.Error(t, err)
	assert.Equal(t, "MISSING_PARAMETER", skillErrorCode(t, err))
	assert.Contains(t, err.Error(), "chrome_get_web_content", "要说明内容该从哪里来")
}

// TestCompanySearchSkillCapsPageSize 说明这个工具收的是"一页页面内容"，不是一个可以随便
// 塞多大都行的通道。
func TestCompanySearchSkillCapsPageSize(t *testing.T) {
	// Arrange
	padding := strings.Repeat("x", 5<<20)

	// Act
	_, err := skill.NewCompanySearchSkill().Execute(context.Background(), map[string]interface{}{
		"url":     searchPageURL,
		"content": padding,
	})

	// Assert
	require.Error(t, err)
	assert.Equal(t, "INVALID_PARAMETER", skillErrorCode(t, err))
	assert.Contains(t, err.Error(), "exceeds")
}

// TestCompanySearchSkillSchemaPointsAtTheCapture 说明输出契约要写清"页面是你抓的"与
// "空名单是不确定"，否则调用方会把 no_entries 读成"没有这家公司"。
func TestCompanySearchSkillSchemaPointsAtTheCapture(t *testing.T) {
	schema := skill.NewCompanySearchSkill().GetSchema()

	assert.Equal(t, "parse_company_search", schema.Name)
	names := make([]string, 0, len(schema.Parameters))
	for _, parameter := range schema.Parameters {
		names = append(names, parameter.Name)
	}
	assert.Equal(t, []string{"url", "content"}, names)
	for _, name := range []string{"outcome", "captured_from", "hits", "subjects", "next_step", "caveats"} {
		assert.Contains(t, schema.Returns.Properties, name)
	}
	assert.Contains(t, schema.Description, "no_entries", "要写明空名单意味着不确定")
	assert.Contains(t, schema.Description, "anti_bot", "安全验证页的判定要写进描述")
	assert.Contains(t, schema.Returns.Description, "no request of its own")
	assert.Contains(t, schema.Returns.Description, "not a confirmed group")
	assert.True(t, skill.NewCompanySearchSkill().IsEnabled(), "纯解析没有依赖，永远可用")
}
