package skill_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/browser"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// companyPageHTML 是一份最小可用的详情页：内嵌 window.pageData，形状与实测一致。
const companyPageHTML = `<html><script>window.pageData = {"isLogin":0,"result":{"pid":"66737550276977",` +
	`"entName":"江门市索琪贸易有限公司","openStatus":"开业","unifiedCode":"91440703MAKNB13060",` +
	`"legalPerson":"朱绿叶","personTitle":"法定代表人","regCapital":"500,000万(元)","startDate":"2026-09-18",` +
	`"industry":"零售业","industryMore":{"industryCode1":"批发和零售业","industryCode2":"零售业"},` +
	`"regAddr":"江门市蓬江区江门万达广场6幢244室","scope":"一般项目：皮革销售","telephone":"-",` +
	`"describe":"成立于2026年09月18日","refreshTime":"2026-09-18 13:24:26"}};</script></html>`

// pageCapturerSpy 顶替浏览器：技能测试不该真的拉起 Chrome。
type pageCapturerSpy struct {
	page   browser.Page
	err    error
	status browser.Status
	target string
}

func (s *pageCapturerSpy) Capture(_ context.Context, target string) (browser.Page, error) {
	s.target = target
	if s.err != nil {
		return browser.Page{}, s.err
	}
	return s.page, nil
}

func (s *pageCapturerSpy) Status() browser.Status { return s.status }

func newCompanyPageCapturerSpy() *pageCapturerSpy {
	return &pageCapturerSpy{
		status: browser.Status{Available: true, ChromePath: "chrome", ProfileDir: "profile"},
		page: browser.Page{
			URL:   "https://aiqicha.baidu.com/company_detail_66737550276977",
			HTML:  companyPageHTML,
			Bytes: len(companyPageHTML),
		},
	}
}

func TestCompanyPageSkillReadsCapturedDetailPage(t *testing.T) {
	capturer := newCompanyPageCapturerSpy()
	target := skill.NewCompanyPageSkill(capturer)

	result, err := target.Execute(context.Background(), map[string]interface{}{
		"url": "https://aiqicha.baidu.com/company_detail_66737550276977",
	})
	require.NoError(t, err)

	assert.Equal(t, "https://aiqicha.baidu.com/company_detail_66737550276977", capturer.target, "URL 要原样交给浏览器")
	encoded, err := marshalToMap(t, result)
	require.NoError(t, err)
	assert.Equal(t, "江门市索琪贸易有限公司", encoded["name"])
	assert.Equal(t, "91440703MAKNB13060", encoded["unified_code"])
	assert.Equal(t, "朱绿叶", encoded["legal_person"])
	assert.Equal(t, false, encoded["logged_in"], "页面 isLogin=0 要如实回显")
	assert.NotContains(t, encoded, "telephone", "页面用 - 占位时不该回一个假号码")
}

// TestCompanyPageSkillRejectsAnythingButDetailPages 说明边界：这个工具用本机登录过的
// profile 取页面，所以只去公司详情页，不做通用网页抓取。
func TestCompanyPageSkillRejectsAnythingButDetailPages(t *testing.T) {
	cases := map[string]string{
		"搜索页":  "https://aiqicha.baidu.com/s?q=%E8%85%BE%E8%AE%AF",
		"别的站点": "https://example.com/company_detail_1",
		"首页":   "https://aiqicha.baidu.com/",
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			capturer := newCompanyPageCapturerSpy()
			_, err := skill.NewCompanyPageSkill(capturer).Execute(context.Background(), map[string]interface{}{"url": target})
			require.Error(t, err)
			assert.Equal(t, "INVALID_PARAMETER", skillErrorCode(t, err))
			assert.Empty(t, capturer.target, "地址不合规时不该拉起浏览器")
		})
	}
}

func TestCompanyPageSkillReportsUnavailableBrowser(t *testing.T) {
	capturer := newCompanyPageCapturerSpy()
	capturer.status = browser.Status{Reason: "browser capture is disabled: set browser.enabled=true"}
	_, err := skill.NewCompanyPageSkill(capturer).Execute(context.Background(), map[string]interface{}{
		"url": "https://aiqicha.baidu.com/company_detail_66737550276977",
	})
	require.Error(t, err)
	assert.Equal(t, "COMPANY_PAGE_FAILED", skillErrorCode(t, err))

	withoutCapturer := skill.NewCompanyPageSkill(nil)
	_, err = withoutCapturer.Execute(context.Background(), map[string]interface{}{
		"url": "https://aiqicha.baidu.com/company_detail_66737550276977",
	})
	require.Error(t, err)
	assert.Equal(t, "COMPANY_PAGE_FAILED", skillErrorCode(t, err), "没装配浏览器时要说明是配置问题，而不是抓取失败")
}

// TestCompanyPageSkillKeepsExtractionReason 说明被安全验证拦住时，错误信息要能让人
// 知道下一步做什么，而不是只回一句"失败"。
func TestCompanyPageSkillKeepsExtractionReason(t *testing.T) {
	capturer := newCompanyPageCapturerSpy()
	capturer.page.HTML = `<html><body>百度安全验证</body></html>`

	_, err := skill.NewCompanyPageSkill(capturer).Execute(context.Background(), map[string]interface{}{
		"url": "https://aiqicha.baidu.com/company_detail_66737550276977",
	})
	require.Error(t, err)
	assert.Equal(t, "COMPANY_PAGE_FAILED", skillErrorCode(t, err))
	assert.Contains(t, err.Error(), "company_detail_")
}

func TestCompanyPageSkillNeedsURL(t *testing.T) {
	_, err := skill.NewCompanyPageSkill(newCompanyPageCapturerSpy()).Execute(context.Background(), map[string]interface{}{})
	require.Error(t, err)
	assert.Equal(t, "MISSING_PARAMETER", skillErrorCode(t, err))
}

// TestCompanyPageSkillSchemaNamesWhatItCannotReturn 说明输出契约必须写清"页签后面的
// 数据没有"，否则模型会把"没有股东字段"当成"这家公司没有股东"。
func TestCompanyPageSkillSchemaNamesWhatItCannotReturn(t *testing.T) {
	schema := skill.NewCompanyPageSkill(newCompanyPageCapturerSpy()).GetSchema()
	assert.Equal(t, "fetch_company_page", schema.Name)
	for _, name := range []string{"pid", "name", "unified_code", "legal_person", "scope", "beneficiary", "logged_in"} {
		assert.Contains(t, schema.Returns.Properties, name)
	}
	assert.Contains(t, schema.Description, "company_detail_")
	assert.Contains(t, schema.Description, "captcha")
	assert.Contains(t, schema.Returns.Description, "tabs")
}

func marshalToMap(t *testing.T, value interface{}) (map[string]interface{}, error) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}
