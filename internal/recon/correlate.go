package recon

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// 关联推断的种类。每一种都是"共享某个属性"，不是"确认同一主体"。
const (
	// RelationSameCertificate：资产用了同一张证书（或同一指纹）。
	RelationSameCertificate = "same_certificate"
	// RelationSameIconHash：资产的图标指纹相同。
	RelationSameIconHash = "same_icon_hash"
	// RelationSameTitle：跨主机出现了同一个页面标题。
	RelationSameTitle = "same_title_across_hosts"
)

// RelationCaveat 跟着每一条关联一起返回。它必须说清两件事：这是推断不是事实；
// 持股与关联关系不能自动扩充主动测试授权范围。
const RelationCaveat = "This is an inference from a shared attribute, not a fact: the same certificate, icon or title does not prove the assets belong to one entity. It is a lead to verify, and it does not widen authorized testing scope."

// relationRules 是每种关联的置信度与"为什么是这个数"。数值是启发式起点，不是
// 统计结果；它只用来排序与决定"要不要看一眼"，不能当判定依据。
var relationRules = map[string]struct {
	Confidence float64
	Why        string
}{
	RelationSameCertificate: {
		Confidence: 0.5,
		Why:        "one certificate serving several hosts usually means one operator, but CDNs, shared hosting and multi-tenant platforms hand the same certificate to unrelated customers",
	},
	RelationSameIconHash: {
		Confidence: 0.35,
		Why:        "favicon fingerprints are heavily reused by site templates, CMS themes and open-source frameworks, so a match is a hint rather than a link",
	},
	RelationSameTitle: {
		Confidence: 0.3,
		Why:        "page titles such as a login form title are extremely common, so an equal title is weak evidence on its own",
	},
}

// relationConfidence 返回某种关联的置信度；未知种类返回 0 与空说明。
func relationConfidence(kind string) (float64, string) {
	rule, ok := relationRules[kind]
	if !ok {
		return 0, ""
	}
	return rule.Confidence, rule.Why
}

// Relation 是一条带置信度的关联推断。
type Relation struct {
	Kind string `json:"kind"`
	// From / To 是资产去重键；To 挂在 From 上（星形结构），组内成员因此不会两两
	// 组合出一堆重复边。
	From       string  `json:"from"`
	To         string  `json:"to"`
	Confidence float64 `json:"confidence"`
	Basis      string  `json:"basis"`
	Caveat     string  `json:"caveat"`
}

// Correlate 从资产属性里推断关联。它只做本地计算，不发起任何请求；每产出一条
// 关联都会申请一次 BudgetRelations 预算，超限就停下并如实返回截断。
func Correlate(assets []Asset, budget *Budget, stage StageName) ([]Relation, error) {
	groupings := []struct {
		kind  string
		label string
		value func(Asset) string
	}{
		{RelationSameCertificate, "certificate fingerprint", func(asset Asset) string { return asset.Cert }},
		{RelationSameIconHash, "icon fingerprint", func(asset Asset) string { return asset.Icon }},
		{RelationSameTitle, "page title", func(asset Asset) string { return normalizeTitle(asset.Title) }},
	}

	relations := make([]Relation, 0, 8)
	for _, grouping := range groupings {
		groups := make(map[string][]string)
		for _, asset := range assets {
			value := strings.TrimSpace(grouping.value(asset))
			if value == "" {
				continue
			}
			groups[value] = append(groups[value], asset.Key)
		}
		values := make([]string, 0, len(groups))
		for value := range groups {
			values = append(values, value)
		}
		sort.Strings(values)

		for _, value := range values {
			members := groups[value]
			if len(members) < 2 {
				continue
			}
			sort.Strings(members)
			confidence, why := relationConfidence(grouping.kind)
			for _, member := range members[1:] {
				if budget != nil {
					if err := budget.Take(BudgetRelations, 1, stage); err != nil {
						return relations, err
					}
				}
				relations = append(relations, Relation{
					Kind:       grouping.kind,
					From:       members[0],
					To:         member,
					Confidence: confidence,
					Basis: fmt.Sprintf("%s %s is shared by %d assets; %s",
						grouping.label, displayValue(value), len(members), why),
					Caveat: RelationCaveat,
				})
			}
		}
	}
	return relations, nil
}

// genericTitles 是"任何站点都可能出现的"标题：它们相等说明不了任何事，直接不参与
// 关联推断，免得把一堆无关资产连成一张网。
var genericTitles = map[string]bool{
	"首页": true, "登录": true, "后台登录": true, "管理系统": true, "网站首页": true,
	"home": true, "login": true, "index": true, "welcome": true, "dashboard": true,
	"error": true, "无标题文档": true,
}

// normalizeTitle 把标题归一成可以比较的形态；太短或太通用的标题返回空，表示
// "不参与推断"。
func normalizeTitle(raw string) string {
	title := strings.ToLower(strings.Join(strings.Fields(raw), " "))
	if utf8.RuneCountInString(title) < 6 {
		return ""
	}
	if genericTitles[title] {
		return ""
	}
	return title
}

// displayValue 截断过长的指纹；关联里只需要能对上号的前缀。
func displayValue(value string) string {
	const limit = 24
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}
