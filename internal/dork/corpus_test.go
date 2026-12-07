package dork_test

import (
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/dork"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 内置语料是下发给调用方的合同的一部分，所以它必须先过自己的校验。
func TestDefaultCorpusIsValid(t *testing.T) {
	corpus := dork.DefaultCorpus()
	require.NotEmpty(t, corpus)
	require.NoError(t, dork.Validate(corpus))
}

// 七个分组一个都不能少，两条通道都得有模板：少一个分组意味着"这类目标我们没语料"，
// 调用方却看不出是漏了还是本来就没有。
func TestEveryGroupAndChannelIsCovered(t *testing.T) {
	corpus := dork.DefaultCorpus()
	byGroup := map[dork.Group]int{}
	channels := map[dork.Channel]int{}
	for _, template := range corpus {
		byGroup[template.Group]++
		channels[template.Channel]++
	}
	require.Len(t, byGroup, len(dork.Groups()), "every declared group needs at least one template")
	for _, group := range dork.Groups() {
		assert.NotEmpty(t, byGroup[group], "group %s has no template", group)
		assert.NotEmpty(t, dork.GroupTitle(group), "group %s has no display title", group)
		assert.NotEmpty(t, dork.GroupPurpose(group), "group %s has no purpose", group)
	}
	assert.NotEmpty(t, channels[dork.ChannelWeb], "the web channel needs templates")
	assert.NotEmpty(t, channels[dork.ChannelGitHub], "the github channel needs templates")
}

// 每条模板都要能针对一个目标渲染成可执行语句：残留花括号或丢掉目标都说明渲染坏了。
func TestEveryTemplateRendersForATarget(t *testing.T) {
	for _, template := range dork.DefaultCorpus() {
		t.Run(template.ID, func(t *testing.T) {
			rendered, err := dork.Render(template, "example.com")
			require.NoError(t, err)
			assert.Contains(t, rendered, "example.com")
			assert.NotContains(t, rendered, "{")
			assert.NotContains(t, rendered, "}")
			assert.NotEmpty(t, strings.TrimSpace(rendered))
		})
	}
}

// 仓库里只允许留我们自己写的参数化模板。公开清单（GHDB / GitDorker）没有核实过
// 许可，不能整份拷进来；这条用例把"每条模板都带占位符"变成机械约束。
func TestCorpusKeepsOnlyOurOwnParameterisedTemplates(t *testing.T) {
	for _, template := range dork.DefaultCorpus() {
		assert.Contains(t, template.Query, dork.Placeholder,
			"template %s looks like a static list entry rather than a parameterised template", template.ID)
	}
}

func TestValidateRejectsBrokenCorpus(t *testing.T) {
	valid := dork.Template{
		ID: "web-x", Group: dork.GroupLogin, Channel: dork.ChannelWeb,
		Query:     "site:{target} inurl:admin",
		Operators: []dork.Operator{dork.OperatorSite, dork.OperatorInURL},
		Note:      "note",
	}
	cases := map[string][]dork.Template{
		"empty id":            {{ID: "", Group: dork.GroupLogin, Channel: dork.ChannelWeb, Query: "site:{target}", Note: "n"}},
		"duplicate id":        {valid, valid},
		"unknown group":       {{ID: "a", Group: "nope", Channel: dork.ChannelWeb, Query: "site:{target}", Note: "n"}},
		"unknown channel":     {{ID: "b", Group: dork.GroupLogin, Channel: "ftp", Query: "site:{target}", Note: "n"}},
		"missing placeholder": {{ID: "c", Group: dork.GroupLogin, Channel: dork.ChannelWeb, Query: "site:example.com", Note: "n"}},
		"unknown placeholder": {{ID: "d", Group: dork.GroupLogin, Channel: dork.ChannelWeb, Query: "site:{domain}", Note: "n"}},
		"unbalanced brace":    {{ID: "e", Group: dork.GroupLogin, Channel: dork.ChannelWeb, Query: "site:{target", Note: "n"}},
		"stray closing brace": {{ID: "f", Group: dork.GroupLogin, Channel: dork.ChannelWeb, Query: "site:{target}}", Note: "n"}},
		"empty note":          {{ID: "g", Group: dork.GroupLogin, Channel: dork.ChannelWeb, Query: "site:{target}", Note: " "}},
		"undeclared operator": {{
			ID: "h", Group: dork.GroupLogin, Channel: dork.ChannelWeb,
			Query: "site:{target} inurl:admin", Note: "n",
		}},
		"over-declared operator": {{
			ID: "i", Group: dork.GroupLogin, Channel: dork.ChannelWeb,
			Query: "site:{target}", Operators: []dork.Operator{dork.OperatorSite, dork.OperatorInURL}, Note: "n",
		}},
		"unknown operator": {{
			ID: "j", Group: dork.GroupLogin, Channel: dork.ChannelWeb,
			Query: "site:{target}", Operators: []dork.Operator{dork.OperatorSite, "cache:"}, Note: "n",
		}},
		"duplicate operator": {{
			ID: "k", Group: dork.GroupLogin, Channel: dork.ChannelWeb,
			Query: "site:{target}", Operators: []dork.Operator{dork.OperatorSite, dork.OperatorSite}, Note: "n",
		}},
		"phrase not declared": {{
			ID: "l", Group: dork.GroupLogin, Channel: dork.ChannelWeb,
			Query: `site:{target} "Parent Directory"`, Operators: []dork.Operator{dork.OperatorSite}, Note: "n",
		}},
	}
	for name, corpus := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Error(t, dork.Validate(corpus))
		})
	}
	require.NoError(t, dork.Validate([]dork.Template{valid}))
}

func TestFilterByGroupAndChannel(t *testing.T) {
	corpus := dork.DefaultCorpus()

	all, err := dork.Filter(corpus, nil, "")
	require.NoError(t, err)
	assert.Len(t, all, len(corpus))

	both, err := dork.Filter(corpus, nil, "both")
	require.NoError(t, err)
	assert.Len(t, both, len(corpus))

	webOnly, err := dork.Filter(corpus, nil, "web")
	require.NoError(t, err)
	require.NotEmpty(t, webOnly)
	for _, template := range webOnly {
		assert.Equal(t, dork.ChannelWeb, template.Channel)
	}

	githubSecrets, err := dork.Filter(corpus, []string{"github_secrets"}, "")
	require.NoError(t, err)
	require.NotEmpty(t, githubSecrets)
	for _, template := range githubSecrets {
		assert.Equal(t, dork.GroupGitHubSecrets, template.Group)
	}

	loginOnly, err := dork.Filter(corpus, []string{"login"}, "")
	require.NoError(t, err)
	assert.Len(t, loginOnly, 4)

	_, err = dork.Filter(corpus, []string{"nope"}, "")
	assert.Error(t, err)
	_, err = dork.Filter(corpus, nil, "ftp")
	assert.Error(t, err)
}

// 下发结果按固定分组顺序排，空分组不出现，总数与筛出来的条数一致。
func TestBuildListingGroupsTemplatesInAStableOrder(t *testing.T) {
	all, err := dork.Filter(dork.DefaultCorpus(), nil, "")
	require.NoError(t, err)
	listing, err := dork.BuildListing(all, "example.com", "")
	require.NoError(t, err)

	assert.Equal(t, "example.com", listing.Target)
	assert.Equal(t, dork.ChannelBoth, listing.Channel)
	assert.Equal(t, len(dork.DefaultCorpus()), listing.Total)
	assert.NotEmpty(t, listing.HowToRun)
	assert.Contains(t, listing.Caveat, "never sends a search request")

	require.Len(t, listing.Groups, len(dork.Groups()))
	for index, group := range listing.Groups {
		assert.Equal(t, dork.Groups()[index], group.Group, "groups must follow the declared order")
		assert.NotEmpty(t, group.Templates)
		assert.NotEmpty(t, group.Title)
		for _, entry := range group.Templates {
			assert.NotContains(t, entry.Query, dork.Placeholder)
			assert.Contains(t, entry.Query, "example.com")
		}
	}

	webTemplates, err := dork.Filter(dork.DefaultCorpus(), nil, "web")
	require.NoError(t, err)
	webOnly, err := dork.BuildListing(webTemplates, "", "web")
	require.NoError(t, err)
	assert.Equal(t, "web", webOnly.Channel)
	assert.Empty(t, webOnly.Target)
	for _, group := range webOnly.Groups {
		for _, entry := range group.Templates {
			assert.Equal(t, dork.ChannelWeb, entry.Channel)
			// 没给 target 时下发模板原文，占位符保持原样。
			assert.Contains(t, entry.Query, dork.Placeholder)
		}
	}
	_, err = dork.BuildListing(webTemplates, "bad\"target", "web")
	assert.Error(t, err)
}

func TestRenderRejectsUnsafeTargets(t *testing.T) {
	template := dork.DefaultCorpus()[0]
	for _, target := range []string{"", "   ", "example.com\"", "example.com{target}", "line\nbreak", "tab\there"} {
		_, err := dork.Render(template, target)
		assert.Errorf(t, err, "target %q must be rejected", target)
	}
}

// 定向组的模板要能直接拿去用：它不许依赖实测中被静默忽略、或会把查询拦成空结果的
// 算子（矩阵见 docs/WEBSEARCH_OPERATORS.md）。定向查询的价值就在这里——它比通用
// dork 更不容易给出误导性的空结果。
func TestTargetedGroupOnlyUsesReliableOperators(t *testing.T) {
	unreliable := map[dork.Operator]string{
		dork.OperatorInURL:   "实测会把查询拦成空结果",
		dork.OperatorInTitle: "实测被静默忽略，查询退化成关键词匹配",
		dork.OperatorInText:  "不在后端语法里，同样会被拦空",
	}
	counted := 0
	for _, template := range dork.DefaultCorpus() {
		if template.Group != dork.GroupTargeted {
			continue
		}
		counted++
		for _, operator := range template.Operators {
			reason, flaky := unreliable[operator]
			assert.Falsef(t, flaky, "targeted template %s depends on %s: %s", template.ID, operator, reason)
		}
	}
	assert.NotEmpty(t, counted, "the targeted group must ship templates")
}

// filetype: 的取值不在后端支持的集合里时，整个查询通常被判废，而不是返回零条结果。
// 这条只约束定向组：它承诺"算子被后端丢掉时仍然成立"。
func TestTargetedGroupKeepsFiletypeValuesInsideTheSupportedSet(t *testing.T) {
	supported := map[string]bool{
		"pdf": true, "doc": true, "docx": true, "xls": true, "xlsx": true,
		"ppt": true, "pptx": true, "html": true,
	}
	for _, template := range dork.DefaultCorpus() {
		if template.Group != dork.GroupTargeted || template.Channel != dork.ChannelWeb {
			continue
		}
		for _, value := range filetypeValues(template.Query) {
			assert.Truef(t, supported[value],
				"targeted template %s asks for filetype:%s, which the measured backend does not offer", template.ID, value)
		}
	}
}

// filetypeValues 取出查询语句里 filetype: 后面跟的值。
func filetypeValues(query string) []string {
	values := []string{}
	for _, field := range strings.Fields(query) {
		if strings.HasPrefix(field, "filetype:") {
			values = append(values, strings.TrimPrefix(field, "filetype:"))
		}
	}
	return values
}

// 定向组的每一条 web 模板都必须带引号精确串做锚点。
//
// 这条约束是实测结论直接转成的：算子在后端上会被静默忽略，或者让整个查询被拦空
// （site: 尤其抖动，同一条查询时好时坏）。查询里只要有引号内的目标资产，最坏情况
// 也只是退化成"精确串 + 几个关键词"，仍然指向同一个资产，不会变成泛搜。
func TestTargetedWebTemplatesAlwaysAnchorOnTheExactString(t *testing.T) {
	counted := 0
	for _, template := range dork.DefaultCorpus() {
		if template.Group != dork.GroupTargeted || template.Channel != dork.ChannelWeb {
			continue
		}
		counted++
		assert.Containsf(t, template.Query, `"{target}"`,
			"targeted template %s is not anchored on the exact string: if its operators are dropped it degrades into a generic keyword query", template.ID)
	}
	assert.NotEmpty(t, counted, "the targeted group must ship web templates")
}

// 下发结果必须把每条查询依赖的算子带出去，否则调用方看不出这条查询在哪个后端上不可信。
func TestListingCarriesTheDeclaredOperators(t *testing.T) {
	corpus := dork.DefaultCorpus()
	listing, err := dork.BuildListing(corpus, "example.com", "")
	require.NoError(t, err)

	byID := map[string]dork.Entry{}
	for _, group := range listing.Groups {
		for _, entry := range group.Templates {
			byID[entry.ID] = entry
		}
	}
	require.Len(t, byID, len(corpus))
	for _, template := range corpus {
		entry, ok := byID[template.ID]
		require.Truef(t, ok, "template %s is missing from the listing", template.ID)
		assert.Equalf(t, template.Operators, entry.Operators, "template %s must carry its declared operators downstream", template.ID)
	}
}
