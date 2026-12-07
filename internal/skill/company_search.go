package skill

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/aiqicha"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
)

// maxSearchContentBytes 是一次能接受的页面内容上限。搜索页整页 HTML 也就几百 KB，
// 比这大得多的东西不是我们要的那种页面，早点拒掉，不让解析器去啃它。
const maxSearchContentBytes = 4 << 20

// brandSearchRelation 是这一批种子的关系原值。它们是按品牌词搜出来的候选，不是已经
// 确认的股权或投资关系；种子的 relation 会原样带进证据，所以这里照实写"品牌搜索"，
// 不拿"股东"或"控股"去顶替。
const brandSearchRelation = "brand_search"

// companySearchNextStep 是拿到名单之后该做什么。这句话必须跟着结果一起回去：名单本身
// 只是线索，把它当结论用是这个工具最容易被用错的地方。
const companySearchNextStep = "Feed subjects[] into expand_entity (its subjects parameter) to expand each candidate into filings, domains and assets. Then confirm group membership with separate evidence - the same legal representative, the same email domain, or an actual equity relation - before treating these companies as one entity or adding them to any scope."

// CompanySearchSkill 解析调用方抓回来的爱企查搜索页，把它变成一批候选主体。
//
// 它自己不抓页面，也不发任何请求：搜索页在无头浏览器下必然撞上百度安全验证（滑块）。
// 调用方用本机已登录的可见浏览器把页面取回来（Chrome MCP 的 chrome_navigate 打开
// /s?q=<关键词>，chrome_get_web_content 取渲染后的内容），本技能只做解析与拼种子。
// 因此它没有任何依赖，也不需要凭据和配置。
type CompanySearchSkill struct{}

func NewCompanySearchSkill() *CompanySearchSkill { return &CompanySearchSkill{} }

func (s *CompanySearchSkill) Name() string { return "parse_company_search" }

// companySearchSkillDescription 必须讲清四件事：页面是调用方抓的、只有公司形态的名字
// 会被收下、空的名单是不确定而不是没有、结果怎么接着用。搜品牌词比搜单位全名效果好得
// 多（一次带出一批同系公司），这句话要写在工具描述里，否则调用方不会想到用它。
const companySearchSkillDescription = "Parse an Aiqicha (爱企查) company search page that YOU captured, and turn it into candidate subjects ready for expand_entity. This tool sends no request of its own: the search URL /s?q=<keyword> always hits Baidu's slider captcha in a headless browser, so capture the rendered page with your own logged-in visible browser first (Chrome MCP: chrome_navigate to https://aiqicha.baidu.com/s?q=<keyword>, then chrome_get_web_content) and pass that content here together with the page URL. Searching a brand or short name beats searching one full company name: one query returns many same-family companies, while a detail page answers about exactly one. Only entries whose name carries a company form (有限公司 / 股份有限公司 / 分公司 / 集团 / 事务所) are returned; brand, project and person entries on the same page are dropped. What comes back is a candidate list, not a shareholding tree: the same keyword also pulls in unrelated companies that happen to share those words, so confirm membership with separate evidence before treating them as one entity. Read outcome before the list: ok means entries were parsed, no_entries means the page carried none - which is uncertainty, not absence (a genuine no-match, a changed layout and an early capture look the same) - and a captcha page fails with outcome anti_bot rather than pretending to be an empty result. subjects[] is the parsed list already shaped as expand_entity seeds, so the usual move is to hand it straight to expand_entity. Field values are copied verbatim from the page, including its own units; a blank field means the page did not show that item, not that the fact does not exist."

func (s *CompanySearchSkill) Description() string { return companySearchSkillDescription }

func (s *CompanySearchSkill) Version() string { return "1.0.0" }

// companySearchResult 是本技能交给调用方的东西：解析出来的名单，加上按 expand_entity
// 的种子结构拼好的 subjects[]。种子在这里拼而不是让调用方自己拼：命中记录的字段名是
// 页面上的那一套，种子的字段名是 recon 的那一套，这个映射只写一处。
type companySearchResult struct {
	SourceURL    string               `json:"source_url"`
	Keyword      string               `json:"keyword"`
	Outcome      aiqicha.Outcome      `json:"outcome"`
	CapturedFrom string               `json:"captured_from"`
	LoggedIn     bool                 `json:"logged_in"`
	Hits         []aiqicha.SearchHit  `json:"hits"`
	Subjects     []recon.SubjectInput `json:"subjects"`
	NextStep     string               `json:"next_step"`
	Caveats      []string             `json:"caveats"`
}

func (s *CompanySearchSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rawURL := strings.TrimSpace(paramString(params, "url"))
	if rawURL == "" {
		return nil, ErrMissingParameter("url (the https://aiqicha.baidu.com/s?q=<keyword> search page address you captured)")
	}
	if _, err := aiqicha.ValidateSearchURL(rawURL); err != nil {
		// 地址不合规是调用方改一下就成的事，所以给参数错误而不是解析失败。
		return nil, &SkillError{Code: "INVALID_PARAMETER", Message: "invalid parameter url: " + err.Error()}
	}
	content := paramString(params, "content")
	if strings.TrimSpace(content) == "" {
		return nil, ErrMissingParameter("content (the rendered search page content, e.g. the chrome_get_web_content return value)")
	}
	if len(content) > maxSearchContentBytes {
		return nil, &SkillError{
			Code:    "INVALID_PARAMETER",
			Message: fmt.Sprintf("invalid parameter content: %d bytes exceeds the %d-byte limit for one search page", len(content), maxSearchContentBytes),
		}
	}

	family, err := aiqicha.ParseSearch(content, rawURL)
	if err != nil {
		return nil, ErrCompanySearchFailed(err)
	}
	// 契约把 hits/subjects 声明成 array：nil 切片会序列化成 null，和声明对不上。
	// 这里统一归一成空集合。
	hits := family.Hits
	if hits == nil {
		hits = []aiqicha.SearchHit{}
	}
	subjects := BrandSearchSubjects(family)
	if subjects == nil {
		subjects = []recon.SubjectInput{}
	}
	return companySearchResult{
		SourceURL:    family.SourceURL,
		Keyword:      family.Keyword,
		Outcome:      family.Outcome,
		CapturedFrom: family.CapturedFrom,
		LoggedIn:     family.LoggedIn,
		Hits:         hits,
		Subjects:     subjects,
		NextStep:     companySearchNextStep,
		Caveats:      family.Caveats,
	}, nil
}

// BrandSearchSubjects 把命中的公司拼成种子。来源写 external_list：这份名单不是本服务
// 产出的，是调用方从外部带回来的；source_ref 指向那一页，好让每条结论都能回到来源。
// 名字一个字都不动地照抄：上游是字符精确匹配，改过的名字查不出东西。
//
// 导出是给命令行用的（company search --format subjects 直接打这个数组，喂给 recon 的
// --list），映射只写在这里一处。
func BrandSearchSubjects(family *aiqicha.BrandFamily) []recon.SubjectInput {
	if len(family.Hits) == 0 {
		return nil
	}
	now := time.Now().UTC()
	subjects := make([]recon.SubjectInput, 0, len(family.Hits))
	for _, hit := range family.Hits {
		name := strings.TrimSpace(hit.Name)
		if name == "" {
			continue
		}
		subjects = append(subjects, recon.SubjectInput{
			UnitName:   name,
			Relation:   brandSearchRelation,
			Source:     recon.SourceExternalList,
			SourceRef:  family.SourceURL,
			ProvidedAt: &now,
		})
	}
	return subjects
}

func (s *CompanySearchSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "parse_company_search",
		Description: companySearchSkillDescription,
		Parameters: []ParameterSchema{
			{
				Name:        "url",
				Type:        "string",
				Description: "Aiqicha search page address you captured, e.g. https://aiqicha.baidu.com/s?q=传胜供应链. Only /s?q=<keyword> on aiqicha.baidu.com is accepted; a company detail page goes to fetch_company_page instead",
				Required:    true,
				MinLength:   1,
			},
			{
				Name:        "content",
				Type:        "string",
				Description: "The rendered page content, HTML or text, returned by your own capture (Chrome MCP chrome_get_web_content works as-is). Both the page's embedded window.pageData and its rendered text are parsed",
				Required:    true,
				MinLength:   1,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "The candidate companies found on that search page plus the same list shaped as expand_entity seeds. Read outcome first, then the caveats: these are fuzzy, relevance-ranked hits, not a confirmed group. This service made no request of its own and verified nothing on that page",
			Required:    []string{"source_url", "keyword", "outcome", "captured_from", "logged_in", "hits", "subjects", "next_step", "caveats"},
			Properties: map[string]interface{}{
				"source_url":    scalarProp("string", "The search page address that was parsed, as passed in"),
				"keyword":       scalarProp("string", "The q parameter of that address: the keyword this list is a result set for"),
				"outcome":       enumProp("string", "ok when entries were parsed; no_entries when the page carried no recognizable entry (uncertainty, not absence). A captcha page fails the call with outcome anti_bot instead of returning this object", string(aiqicha.OutcomeOK), string(aiqicha.OutcomeNoEntries)),
				"captured_from": enumProp("string", "Which shape of the page the list was read from: page_data is the embedded window.pageData (richer, carries pid), rendered_text is the visible text", "page_data", "rendered_text"),
				"logged_in":     scalarProp("boolean", "Whether the captured page reported a login session (page_data only; false on the text path, where that information is simply absent). Fields here are public, so a logged-out capture is still usable"),
				"hits": arrayProp("The parsed entries, in the page's own relevance order, deduplicated by company name. Brand, project and person entries are dropped", objectProp(
					"One company entry as shown on the search page; values are verbatim",
					[]string{"name"},
					map[string]interface{}{
						"name":         scalarProp("string", "Registered company name as the page shows it"),
						"status":       scalarProp("string", "Business status as the page shows it, e.g. 开业/存续/注销"),
						"legal_person": scalarProp("string", "Legal representative the page lists for this entry"),
						"reg_capital":  scalarProp("string", "Registered capital exactly as rendered, including its own unit, e.g. 1,000万(元)"),
						"start_date":   scalarProp("string", "Establishment date as shown"),
						"telephone":    scalarProp("string", "Phone the page lists for this entry"),
						"email":        scalarProp("string", "Email the page lists for this entry"),
						"address":      scalarProp("string", "Registered address as shown"),
						"pid":          scalarProp("string", "Aiqicha company id, present only when the page's embedded data carried one"),
						"detail_url":   scalarProp("string", "Detail page address built from pid; absent when the page carried no pid"),
					})),
				"subjects": arrayProp("The same list already shaped as expand_entity seeds: unit_name is the verbatim company name, relation is brand_search, source is external_list and source_ref is source_url. Hand this straight to expand_entity's subjects parameter", objectProp(
					"One seed for expand_entity",
					[]string{"unit_name", "relation", "source", "source_ref"},
					map[string]interface{}{
						"unit_name":   scalarProp("string", "Company name copied verbatim from the page: the ICP upstream matches character-exactly, so it must not be shortened or rewritten"),
						"relation":    scalarProp("string", "Why this subject is in the list; brand_search means it came from a keyword match, not from a confirmed equity or investment relation"),
						"source":      scalarProp("string", "external_list: this list came from outside this service"),
						"source_ref":  scalarProp("string", "The search page the name was read from"),
						"provided_at": scalarProp("string", "When the list was parsed (RFC3339)"),
					})),
				"next_step": scalarProp("string", "What to do with subjects[] and what still has to be confirmed independently"),
				"caveats":   stringListProp("Fixed statements that must travel with this list: fuzzy hits are not a group, non-company entries were dropped, an empty list is uncertainty, and values are verbatim from the page"),
			},
		},
	}
}

func (s *CompanySearchSkill) IsEnabled() bool { return true }
