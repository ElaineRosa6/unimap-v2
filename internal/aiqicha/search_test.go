package aiqicha

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 搜索页的活页面没有可用的离线样本：这份 fixture 是按参考实现实测记录的字段布局写的
// （每条记录 = 单位名 + 状态 + 法定代表人/注册资本/成立时间/电话/邮箱/地址），并且刻意
// 写成整页没有换行的形态——chrome_get_web_content 的 textContent 就是这样。
const flatSearchPage = `传胜供应链管理（上海）有限公司 开业 法定代表人：黄多多 注册资本：1,000万(元) 成立时间：2019-03-12 电话：021-63360000 邮箱：abc@yumchina.com 地址：上海市浦东新区世纪大道100号 传胜供应链（北京）有限公司 存续 法定代表人：黄多多 注册资本：500万(元) 成立时间：2020-07-01 电话：010-88886666 邮箱：bj@yumchina.com 地址：北京市朝阳区建国路1号 传胜供应链 项目 传胜供应链管理（上海）有限公司 开业 法定代表人：黄多多 传胜供应链（天津）有限公司 注销`

// embeddedSearchPage 是页面内嵌 window.pageData 的形态。容器路径按"要找的企业记录挂在
// 某一层的数组里"来构造，解析器不依赖具体路径。
const embeddedSearchPage = `<html><body><script>window.pageData = {"isLogin":1,"result":{"total":3,"resultList":[{"pid":"66737550276977","entName":"传胜供应链管理（上海）有限公司","openStatus":"开业","legalPerson":"黄多多","regCapital":"1,000万(元)","startDate":"2019-03-12","telephone":"021-63360000","email":"abc@yumchina.com","regAddr":"上海市浦东新区世纪大道100号"},{"pid":"66737550276978","entName":"传胜供应链（北京）有限公司","openStatus":"存续","legalPerson":"黄多多"},{"pid":"","entName":"传胜供应链","openStatus":"开业"},{"pid":"","entName":"传胜供应链（天津）有限公司","openStatus":"注销"}]}};</script></body></html>`

const searchURL = "https://aiqicha.baidu.com/s?q=%E4%BC%A0%E8%83%9C%E4%BE%9B%E5%BA%94%E9%93%BE&t=0"

func TestParseSearchReadsFlatTextWithoutNewlines(t *testing.T) {
	// Arrange：整页没有换行，正是 textContent 的形态
	// Act
	family, err := ParseSearch(flatSearchPage, searchURL)

	// Assert
	require.NoError(t, err, "整页无换行的文本应当能解析")
	require.Equal(t, OutcomeOK, family.Outcome)
	assert.Equal(t, "rendered_text", family.CapturedFrom)
	assert.Equal(t, "传胜供应链", family.Keyword, "关键词从搜索页地址的 q 参数里读")
	require.Len(t, family.Hits, 3, "重复出现的单位名要按名字去重，另外两条各自算一条")

	first := family.Hits[0]
	assert.Equal(t, "传胜供应链管理（上海）有限公司", first.Name)
	assert.Equal(t, "开业", first.Status)
	assert.Equal(t, "黄多多", first.LegalPerson)
	assert.Equal(t, "1,000万(元)", first.RegCapital)
	assert.Equal(t, "2019-03-12", first.StartDate)
	assert.Equal(t, "021-63360000", first.Telephone)
	assert.Equal(t, "abc@yumchina.com", first.Email)
	assert.Equal(t, "上海市浦东新区世纪大道100号", first.Address)

	second := family.Hits[1]
	assert.Equal(t, "传胜供应链（北京）有限公司", second.Name, "地址那一段之后的下一条记录不能被地址吃掉")
	assert.Equal(t, "存续", second.Status)
	assert.Equal(t, "500万(元)", second.RegCapital)
	assert.Equal(t, "北京市朝阳区建国路1号", second.Address, "地址到门牌号为止，后面的品牌条目不算地址")
	assert.Equal(t, "bj@yumchina.com", second.Email)

	third := family.Hits[2]
	assert.Equal(t, "传胜供应链（天津）有限公司", third.Name)
	assert.Equal(t, "注销", third.Status)
	assert.Equal(t, "", third.LegalPerson, "页面上没有的字段留空，不沿用上一条")
	assert.Equal(t, "", third.Email)
}

func TestParseSearchSkipsEntriesThatAreNotCompanies(t *testing.T) {
	// Act
	family, err := ParseSearch(flatSearchPage, searchURL)

	// Assert
	require.NoError(t, err)
	names := make([]string, 0, len(family.Hits))
	for _, hit := range family.Hits {
		names = append(names, hit.Name)
	}
	assert.NotContains(t, names, "传胜供应链", "品牌条目不是能查备案的主体，不收")
}

func TestParseSearchReadsEmbeddedPageData(t *testing.T) {
	// Act
	family, err := ParseSearch(embeddedSearchPage, searchURL)

	// Assert
	require.NoError(t, err)
	require.Equal(t, OutcomeOK, family.Outcome)
	assert.Equal(t, "page_data", family.CapturedFrom, "页面内嵌数据优先，字段最全")
	assert.True(t, family.LoggedIn, "isLogin=1 说明这次渲染带了登录态")
	require.Len(t, family.Hits, 3, "内嵌数据里名为“传胜供应链”的品牌条目要剔除")
	assert.Equal(t, "66737550276977", family.Hits[0].PID)
	assert.Equal(t, "https://aiqicha.baidu.com/company_detail_66737550276977", family.Hits[0].DetailURL)
	assert.Equal(t, "上海市浦东新区世纪大道100号", family.Hits[0].Address)
	assert.Equal(t, "黄多多", family.Hits[1].LegalPerson)
	assert.Equal(t, "https://aiqicha.baidu.com/company_detail_66737550276978", family.Hits[1].DetailURL)
	assert.Equal(t, "", family.Hits[2].PID)
	assert.Equal(t, "", family.Hits[2].DetailURL, "没有 pid 的记录不拼详情页地址，也不猜")
}

func TestParseSearchReportsCaptchaAsAntiBot(t *testing.T) {
	// Arrange
	captcha := `<html><body><div>百度安全验证</div><script src="https://wappass.baidu.com/static/captcha/t"></script></body></html>`

	// Act
	family, err := ParseSearch(captcha, searchURL)

	// Assert
	require.Error(t, err, "安全验证页不是搜索结果，不能当成“没有匹配”")
	assert.Nil(t, family)
	assert.Equal(t, OutcomeAntiBot, OutcomeOf(err))
	assert.Contains(t, err.Error(), "Chrome MCP", "要说清下一步该怎么做")
}

func TestParseSearchTreatsUnrecognizedPageAsNoEntries(t *testing.T) {
	// Arrange：页面渲染出来了，但里面没有一条能认出来的企业记录
	// Act
	family, err := ParseSearch("<html><body><div>暂无相关结果</div></body></html>", searchURL)

	// Assert
	require.NoError(t, err, "空结果是不确定，不是故障")
	require.NotNil(t, family)
	assert.Equal(t, OutcomeNoEntries, family.Outcome)
	assert.Empty(t, family.Hits)
	assert.Contains(t, family.Caveats[2], "uncertainty", "空结果的不确定性声明要跟着结果一起回去")
}

func TestParseSearchRejectsEmptyContent(t *testing.T) {
	// Act
	family, err := ParseSearch("   ", searchURL)

	// Assert
	require.Error(t, err, "没有内容就没有名单，这是调用方要补的东西")
	assert.Nil(t, family)
	assert.Contains(t, err.Error(), "chrome_get_web_content")
}

func TestValidateSearchURL(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantKeyword string
		wantErr     string
	}{
		{name: "搜索页", raw: searchURL, wantKeyword: "传胜供应链"},
		{name: "多余参数不影响", raw: "https://aiqicha.baidu.com/s?t=0&q=腾讯", wantKeyword: "腾讯"},
		{name: "缺 q", raw: "https://aiqicha.baidu.com/s?t=0", wantErr: "q 参数"},
		{name: "详情页走另一个工具", raw: "https://aiqicha.baidu.com/company_detail_123", wantErr: "fetch_company_page"},
		{name: "别的站点", raw: "https://example.com/s?q=x", wantErr: "只解析爱企查"},
		{name: "空地址", raw: "  ", wantErr: "地址是空的"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// Act
			keyword, err := ValidateSearchURL(testCase.raw)

			// Assert
			if testCase.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantKeyword, keyword)
		})
	}
}

func TestParseSearchRequiresSourceURL(t *testing.T) {
	// Act：没有来源地址就说不出这份名单是从哪来的，按规则不写这种结论
	family, err := ParseSearch(flatSearchPage, "")

	// Assert
	require.Error(t, err)
	assert.Nil(t, family)
	assert.Equal(t, OutcomeNoEntries, OutcomeOf(err))
}
