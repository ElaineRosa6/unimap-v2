package recon

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 名单里的域名是人工写的，写法必须容错；根域名的判定必须写在结果里，而不是靠猜。
func TestNormalizeRootDomainAcceptsRealWorldSpellings(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"qq.com", "qq.com"},
		{"QQ.COM.", "qq.com"},
		{"https://www.qq.com/index.html?from=list", "qq.com"},
		{"qq.com:8443", "qq.com"},
		{"user@sub.qq.com", "qq.com"},
		{"  Weixin.QQ.com  ", "qq.com"},
		{"example.com.cn", "example.com.cn"},
		{"sub.example.com.cn", "example.com.cn"},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := NormalizeRootDomain(tc.raw)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// 不带点的是品牌简称不是域名；把它当域名去查等于制造一个查不到的种子。
func TestNormalizeRootDomainRejectsBrandNames(t *testing.T) {
	for _, raw := range []string{"", "   ", "腾讯", "localhost"} {
		_, err := NormalizeRootDomain(raw)
		assert.Error(t, err, "raw=%q", raw)
	}
}

// 只有品牌简称时必须标 needs_resolution，而且不能被丢掉：调用方要看到"为什么没查"。
func TestPrepareSubjectsMarksBrandKeywordAsNeedsResolution(t *testing.T) {
	subjects, dropped := PrepareSubjects(nil, "腾讯", 10)
	require.Len(t, subjects, 1)
	assert.Equal(t, 0, dropped)
	assert.Equal(t, SubjectNeedsResolution, subjects[0].Status)
	assert.Contains(t, subjects[0].Reason, "complete registered company name")
	assert.Equal(t, SourceCallerKeyword, subjects[0].Source)
}

// 域名写法坏掉但有完整单位名时，种子照样能查 ICP——只丢域名，不丢整条种子。
func TestPrepareSubjectsKeepsUnitNameWhenDomainIsUnusable(t *testing.T) {
	subjects, _ := PrepareSubjects([]SubjectInput{{
		UnitName:   "深圳市腾讯计算机系统有限公司",
		RootDomain: "腾讯",
	}}, "", 10)

	require.Len(t, subjects, 1)
	assert.Equal(t, SubjectReady, subjects[0].Status)
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", subjects[0].UnitName)
	assert.Empty(t, subjects[0].RootDomain)
}

// 域名坏掉又没有单位名时就只能标 needs_resolution，并说明原因。
func TestPrepareSubjectsNeedsResolutionWhenDomainIsTheOnlySeedAndUnusable(t *testing.T) {
	subjects, _ := PrepareSubjects([]SubjectInput{{RootDomain: "腾讯"}}, "", 10)
	require.Len(t, subjects, 1)
	assert.Equal(t, SubjectNeedsResolution, subjects[0].Status)
	assert.Contains(t, subjects[0].Reason, "cannot be used")
}

// 外部名单是优先入口：JSON 与 CSV 都要能读，列名要能吃中英文别名。
func TestParseSubjectListReadsJSONAndCSV(t *testing.T) {
	jsonList := `[
	  {"单位名称": "深圳市腾讯计算机系统有限公司", "域名": "qq.com", "关系": "direct", "持股比例": "100%", "来源": "股权名单.csv"},
	  {"unit_name": "腾讯科技（深圳）有限公司", "root_domains": ["tencent.com", "tencent.com.cn"], "relation": "subsidiary", "stake": ">51%"}
	]`
	inputs, err := ParseSubjectList([]byte(jsonList), "json")
	require.NoError(t, err)
	require.Len(t, inputs, 3)
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", inputs[0].UnitName)
	assert.Equal(t, "qq.com", inputs[0].RootDomain)
	assert.Equal(t, "100%", inputs[0].Stake)
	assert.Equal(t, "股权名单.csv", inputs[0].Source)
	assert.Equal(t, "tencent.com", inputs[1].RootDomain)
	assert.Equal(t, "tencent.com.cn", inputs[2].RootDomain)
	assert.Equal(t, ">51%", inputs[2].Stake, "持股比例原值不能被归一化")

	csvList := "单位名,域名,备案号,来源\n深圳市腾讯计算机系统有限公司,qq.com,粤B2-20090059,手工整理\n"
	if !assert.NotEmpty(t, csvList) {
		return
	}
	inputs, err = ParseSubjectList([]byte(csvList), "")
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", inputs[0].UnitName)
	assert.Equal(t, "qq.com", inputs[0].RootDomain)
	assert.Equal(t, "粤B2-20090059", inputs[0].Licence)
	assert.Equal(t, "手工整理", inputs[0].Source)
}

// 两种列名混用、字段顺序打乱也要能读；一条有效行都没有时明确报错，而不是返回空名单。
func TestParseSubjectListReportsUnusableInput(t *testing.T) {
	csvList := "domain,company_name\nqq.com,\n,深圳市腾讯计算机系统有限公司\n"
	inputs, err := ParseSubjectList([]byte(csvList), "")
	require.NoError(t, err)
	require.Len(t, inputs, 2)
	assert.Equal(t, "qq.com", inputs[0].RootDomain)
	assert.Empty(t, inputs[0].UnitName)
	assert.Equal(t, "深圳市腾讯计算机系统有限公司", inputs[1].UnitName)
	assert.Empty(t, inputs[1].RootDomain)

	_, err = ParseSubjectList([]byte("foo,bar\n1,2\n"), "")
	assert.Error(t, err, "没有任何可用行的名单要报错")

	_, err = ParseSubjectList([]byte("{}"), "yaml")
	assert.Error(t, err, "未知格式要报错")
}

// 请求里的三种输入形态合并成有序种子：显式名单在前，然后是单位名与域名，最后是简称。
func TestSubjectInputsFromRequestKeepsCallerOrder(t *testing.T) {
	inputs, err := SubjectInputsFromRequest(Request{
		Subjects:    []SubjectInput{{UnitName: "从名单来的"}},
		UnitNames:   []string{"单位名简写"},
		RootDomains: []string{"qq.com"},
		Keyword:     "腾讯",
	})
	require.NoError(t, err)
	require.Len(t, inputs, 3)
	assert.Equal(t, "从名单来的", inputs[0].UnitName)
	assert.Equal(t, "单位名简写", inputs[1].UnitName)
	assert.Equal(t, "qq.com", inputs[2].RootDomain)
}
