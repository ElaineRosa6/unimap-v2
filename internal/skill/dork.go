package skill

import (
	"context"

	"github.com/ElaineRosa6/unimap-v2/internal/dork"
)

// DorkSkill 下发按用途分组的 dork 语料。
//
// 它不联网，也不代表本服务会去执行这些查询：执行搜索的是调用方自己的搜索能力
// （AI 客户端的 websearch，或调用方加装的搜索类 MCP），命中由
// record_search_evidence 回填。这条边界写在工具形状里，而不是靠约定——服务端
// 没有"去搜一下"的入口。
type DorkSkill struct {
	corpus []dork.Template
}

// NewDorkSkill 建一个语料下发工具；corpus 为空时用内置语料（internal/dork）。
func NewDorkSkill(corpus []dork.Template) *DorkSkill {
	if len(corpus) == 0 {
		corpus = dork.DefaultCorpus()
	}
	return &DorkSkill{corpus: corpus}
}

func (s *DorkSkill) Name() string {
	return "list_dorks"
}

// dorkSkillDescription 把"我们给什么、不给什么"讲全：语料是我们自己写的、出处
// 在文档里、服务端不发查询、空结果不算"没有"。少了任何一句，调用方都可能把
// "拿到了模板"当成"搜过了"。
const dorkSkillDescription = "Hand out dork query templates grouped by purpose (login portals, directory listings, config files, API endpoints, exposed credentials, GitHub secrets, targeted lookups), optionally rendered for a target. The templates cover what to search for, not how to search: this service never sends a search request and never contacts a search engine (no Google scraping, no SERP purchase). Run the returned queries with your own search capability - a websearch tool in the calling agent, or a search MCP you installed - then feed every hit back with record_search_evidence, including the query and the time, so the lead is traceable and de-duplicated. The corpus is written by this project; the public lists (GHDB / Exploit-DB, GitDorker) are deliberately not copied into the repository because their licence was not verified, and the docs link to them instead. Every entry declares the operators it depends on in 'operators', and the behaviour measured for the channel this project ships with is written up in docs/WEBSEARCH_OPERATORS.md: backends differ, and one that does not implement an operator may ignore it (returning loose keyword matches) or reject the query outright (returning nothing) without reporting an error, so treat an empty result as inconclusive, not as proof that nothing exists. Prefer the targeted group once you already hold a concrete asset: render it with a hostname, URL or certificate name rather than a brand, company or unit name, because a generic term returns unrelated same-name sites while a specific host does not. GitHub-channel entries additionally require an authenticated GitHub code search (see the GitHub tools for the branch/size limits)."

func (s *DorkSkill) Description() string {
	return dorkSkillDescription
}

func (s *DorkSkill) Version() string {
	return "1.0.0"
}

func (s *DorkSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	filtered, err := dork.Filter(s.corpus, paramStringSlice(params, "groups"), paramString(params, "channel"))
	if err != nil {
		return nil, &SkillError{Code: "INVALID_PARAMETER", Message: err.Error()}
	}
	listing, err := dork.BuildListing(filtered, paramString(params, "target"), paramString(params, "channel"))
	if err != nil {
		return nil, &SkillError{Code: "INVALID_PARAMETER", Message: err.Error()}
	}
	return listing, nil
}

func (s *DorkSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "list_dorks",
		Description: dorkSkillDescription,
		Parameters: []ParameterSchema{
			{
				Name:        "target",
				Type:        "string",
				Description: "What to substitute for {target}: a domain for the web channel, an organisation or user name for the github channel. Omit to get the raw templates. Quotes, braces and control characters are rejected because they would break the query apart",
			},
			{
				Name:        "groups",
				Type:        "array",
				Description: "Restrict to these groups: login, directory, config, api, credentials, github_secrets, targeted. Omit for all seven",
				ItemsType:   "string",
			},
			{
				Name:        "channel",
				Type:        "string",
				Description: "web (run with your own web search), github (run with GitHub code search) or both. Defaults to both",
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "The selected templates, grouped by purpose and in a fixed group order, plus how_to_run and caveat. Nothing here is a search result: the server ran no query, so this listing carries no hits, no result counts and no evidence. Feed the hits you obtain back through record_search_evidence. An empty groups array would be a contract error, so every declared group is present unless you filtered it out",
			Required:    []string{"channel", "groups", "total", "how_to_run", "caveat"},
			Properties: map[string]interface{}{
				"target":     scalarProp("string", "The value {target} was replaced with; absent when the raw templates were requested"),
				"channel":    enumProp("string", "Which channel this listing covers", "web", "github", "both"),
				"groups":     arrayProp("One entry per selected group, in the fixed order login, directory, config, api, credentials, github_secrets, targeted; empty groups are omitted", dorkGroupSchema()),
				"total":      scalarProp("integer", "Number of templates in this listing"),
				"how_to_run": stringListProp("How to use this listing: run the queries yourself, feed the hits back with record_search_evidence, and treat an empty result as inconclusive"),
				"caveat":     scalarProp("string", "What this listing is not: written by this project, not copied from public lists, and not a search result"),
			},
		},
	}
}

func (s *DorkSkill) IsEnabled() bool {
	return true
}

func dorkGroupSchema() map[string]interface{} {
	return objectProp(
		"One purpose group and its templates",
		[]string{"group", "title", "purpose", "templates"},
		map[string]interface{}{
			"group":   enumProp("string", "Stable group name", "login", "directory", "config", "api", "credentials", "github_secrets", "targeted"),
			"title":   scalarProp("string", "Display name of the group"),
			"purpose": scalarProp("string", "What this group finds and what a hit means"),
			"templates": arrayProp("The queries in this group, in the order the corpus declares", objectProp(
				"One query template",
				[]string{"id", "channel", "query", "operators", "note"},
				map[string]interface{}{
					"id":        scalarProp("string", "Stable template id; cite it when you report which dork produced a hit"),
					"channel":   enumProp("string", "Where to run it", "web", "github"),
					"query":     scalarProp("string", "The query to run with your own search capability"),
					"operators": stringListProp("Search operators this query depends on (site:, -site:, inurl:, intitle:, intext:, filetype:, \"\" for a quoted phrase, org:, path:, filename:). If your backend does not honour one of them the query becomes looser or gets rejected, and the miss carries no signal: see docs/WEBSEARCH_OPERATORS.md recorded behaviour"),
					"note":      scalarProp("string", "What this query looks for and what a hit means"),
				})),
		})
}
