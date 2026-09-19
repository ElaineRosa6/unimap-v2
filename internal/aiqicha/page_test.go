package aiqicha

import (
	"errors"
	"strings"
	"testing"
)

// pageWithJSON 造一个最小可用的详情页：内嵌 window.pageData。等号两侧刻意带空格，
// 与真实页面的写法一致。
func pageWithJSON(t *testing.T, json string) string {
	t.Helper()
	return "<!DOCTYPE html><html><head><script>window.pageData = " + json + ";</script></head><body></body></html>"
}

const companyJSON = `{"isLogin":1,"result":{` +
	`"pid":"66737550276977","entName":"江门市索琪贸易有限公司","openStatus":"开业",` +
	`"unifiedCode":"91440703MAKNB13060","licenseNumber":"440703000684175",` +
	`"legalPerson":"朱绿叶","personTitle":"法定代表人","regCapital":"500,000万(元)",` +
	`"startDate":"2026-09-18","industry":"零售业",` +
	`"industryMore":{"industryCode1":"批发和零售业","industryCode2":"零售业","industryCode3":"纺织、服装及日用品专门零售","industryCode4":"其他日用品零售"},` +
	`"regAddr":"江门市蓬江区江门万达广场6幢244室","scope":"一般项目：皮革销售","telephone":"-","email":"","website":"-",` +
	`"describe":"江门市索琪贸易有限公司成立于2026年09月18日","refreshTime":"2026-09-18 13:24:26",` +
	`"suspectholder":{"titleText":"最终受益人","name":"朱**","ratio":"","tip":"疑似直接或间接拥有25%及以上公司股权"}` +
	`}}`

func TestParseExtractsCompanyFromPageData(t *testing.T) {
	company, err := Parse(pageWithJSON(t, companyJSON), "https://aiqicha.baidu.com/company_detail_66737550276977")
	if err != nil {
		t.Fatalf("解析不应失败：%v", err)
	}
	if company.PID != "66737550276977" || company.Name != "江门市索琪贸易有限公司" {
		t.Errorf("主体标识不符：%+v", company)
	}
	if company.UnifiedCode != "91440703MAKNB13060" || company.LicenseNumber != "440703000684175" {
		t.Errorf("注册号字段不符：%+v", company)
	}
	if company.LegalPerson != "朱绿叶" || company.LegalPersonTitle != "法定代表人" {
		t.Errorf("法定代表人字段不符：%+v", company)
	}
	if company.IndustryPath != "批发和零售业 / 零售业 / 纺织、服装及日用品专门零售 / 其他日用品零售" {
		t.Errorf("行业四级路径不符：%q", company.IndustryPath)
	}
	if company.ProfileURL != "https://aiqicha.baidu.com/company_detail_66737550276977" {
		t.Errorf("规范详情页地址不符：%q", company.ProfileURL)
	}
	if !company.LoggedIn {
		t.Error("isLogin=1 应当体现在结果里")
	}
	if company.Beneficiary == nil || company.Beneficiary.Name != "朱**" {
		t.Errorf("最终受益人块没被采到：%+v", company.Beneficiary)
	}
	// 页面上的 "-" 是"没有这一项"的占位，不能当成数据回给调用方。
	if company.Telephone != "" || company.Website != "" || company.Email != "" {
		t.Errorf("占位符应归一成空值：%+v", company)
	}
}

// TestParseKeepsBracesInsideStringsIntact 说明为什么要括号配平而不是找最后一个 }：
// JSON 字符串里合法地出现 } 和 { 时，粗暴截断会切出一个非法 JSON。
func TestParseKeepsBracesInsideStringsIntact(t *testing.T) {
	tricky := `{"isLogin":0,"result":{"pid":"1","entName":"括号}测试{公司","scope":"经营范围含 } 与 { 和 \" 引号"}}`
	company, err := Parse(pageWithJSON(t, tricky), "https://aiqicha.baidu.com/company_detail_1")
	if err != nil {
		t.Fatalf("解析不应失败：%v", err)
	}
	if company.Name != "括号}测试{公司" {
		t.Errorf("字符串里的括号不该截断 JSON：%q", company.Name)
	}
	if !strings.Contains(company.Scope, "引号") {
		t.Errorf("转义引号后的内容应当保留：%q", company.Scope)
	}
}

// TestParseRecognizesAntiBotPage 说明撞上百度安全验证时要给出可照着改的结论，
// 而不是一句"解析失败"。
func TestParseRecognizesAntiBotPage(t *testing.T) {
	html := `<html><body><div id="captcha">百度安全验证</div></body></html>`
	_, err := Parse(html, "https://aiqicha.baidu.com/s?q=%E8%85%BE%E8%AE%AF")
	if err == nil {
		t.Fatal("安全验证页应当报错")
	}
	if OutcomeOf(err) != OutcomeNoPageData {
		t.Errorf("判定应为 no_page_data，实际 %s", OutcomeOf(err))
	}
	if !strings.Contains(err.Error(), "company_detail_") {
		t.Errorf("错误信息要指出改用详情页地址：%v", err)
	}
}

func TestParseRejectsPagesWithoutCompanyBlock(t *testing.T) {
	cases := []struct {
		name string
		html string
		want Outcome
	}{
		{name: "没有 pageData", html: "<html><body>普通页面</body></html>", want: OutcomeNoPageData},
		{name: "pageData 但没 result", html: pageWithJSON(t, `{"isLogin":0,"queryWord":"腾讯"}`), want: OutcomeNotCompanyDetail},
		{name: "result 里没有 pid", html: pageWithJSON(t, `{"isLogin":0,"result":{"entName":"某公司"}}`), want: OutcomeNotCompanyDetail},
		{name: "JSON 没配对结束", html: "<html>window.pageData = {\"isLogin\":0,\"result\":{</html>", want: OutcomeNoPageData},
		{name: "拼接出错导致非法 JSON", html: "<html>window.pageData = {not json}</html>", want: OutcomeNoPageData},
		{name: "页面为空", html: "", want: OutcomeNoPageData},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Parse(testCase.html, "https://aiqicha.baidu.com/company_detail_1")
			if err == nil {
				t.Fatal("应当报错")
			}
			if got := OutcomeOf(err); got != testCase.want {
				t.Errorf("判定应为 %s，实际 %s（%v）", testCase.want, got, err)
			}
			var extraction *ExtractionError
			if !errors.As(err, &extraction) {
				t.Errorf("错误应当带判定：%v", err)
			}
		})
	}
}

// TestValidateCompanyURLOnlyAcceptsDetailPages 说明这个工具只去公司详情页：它用的是
// 本机登录过的浏览器 profile，不该被拿来逛别的页面。
func TestValidateCompanyURLOnlyAcceptsDetailPages(t *testing.T) {
	accepted := map[string]string{
		"https://aiqicha.baidu.com/company_detail_66737550276977": "66737550276977",
		"https://aiqicha.baidu.com/company_detail_AerjZTfkSh0/":   "AerjZTfkSh0",
		"http://aiqicha.baidu.com/company_detail_123?tab=base":    "123",
	}
	for raw, wantPID := range accepted {
		pid, err := ValidateCompanyURL(raw)
		if err != nil {
			t.Errorf("%q 应当被接受：%v", raw, err)
			continue
		}
		if pid != wantPID {
			t.Errorf("%q 的 pid 应为 %q，实际 %q", raw, wantPID, pid)
		}
	}

	rejected := map[string]string{
		"https://aiqicha.baidu.com/s?q=%E8%85%BE%E8%AE%AF": "搜索页",
		"https://aiqicha.baidu.com/":                       "首页",
		"https://example.com/company_detail_1":             "别的站点",
		"file:///etc/passwd":                               "非 http 协议",
		"https://aiqicha.baidu.com/company_detail_":        "没有 pid",
	}
	for raw, why := range rejected {
		if _, err := ValidateCompanyURL(raw); err == nil {
			t.Errorf("%q 应当被拒绝（%s）", raw, why)
		}
	}
}
