package skill

import (
	"context"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/aiqicha"
	"github.com/ElaineRosa6/unimap-v2/internal/browser"
)

// PageCapturer 是技能需要的浏览器抓取视图（internal/browser.Capturer 满足它）。
// 抽成接口是为了让技能测试不真的拉起浏览器。
type PageCapturer interface {
	Capture(ctx context.Context, target string) (browser.Page, error)
	Status() browser.Status
}

// CompanyPageSkill 抓取爱企查公司详情页并读出页面自带的公开结构化数据。
//
// 它只做公司详情页：搜索页在 headless 下会撞上百度安全验证，股东、对外投资这类页签
// 后面的数据要点击才出，本技能不做。凭据留在浏览器 profile 里，技能不接触 Cookie。
type CompanyPageSkill struct {
	capturer PageCapturer
}

// companyPageSkillDescription 写一次、两处用（技能描述与 schema 描述），避免漂移。
// 必须写死的三件事：只接受公司详情页地址、只回页面自带的公开字段、页签后面的数据没有。
const companyPageSkillDescription = "Fetch one Aiqicha (爱企查) company detail page with the locally logged-in browser profile and read the structured public data the page itself embeds (name, unified social credit code, legal representative, registered capital, establishment date, status, registered address, business scope, industry classification, phone/email/website, company introduction, suspected ultimate beneficiary, page update time). Pass the company detail URL: only https://aiqicha.baidu.com/company_detail_<pid> is accepted. Detail pages render server-side, so this works without clicking anything; the search URL /s?q= always hits Baidu's slider captcha in headless mode and is rejected up front. Shareholders, key personnel, outbound investments and change history sit behind page tabs that only load on click, so this tool does not return them. Credentials stay inside the browser profile: nothing here sends a cookieless request or handles Cookies itself."

func NewCompanyPageSkill(capturer PageCapturer) *CompanyPageSkill {
	return &CompanyPageSkill{capturer: capturer}
}

func (s *CompanyPageSkill) Name() string { return "fetch_company_page" }

func (s *CompanyPageSkill) Description() string { return companyPageSkillDescription }

func (s *CompanyPageSkill) Version() string { return "1.0.0" }

func (s *CompanyPageSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	rawURL := strings.TrimSpace(paramString(params, "url"))
	if rawURL == "" {
		return nil, ErrMissingParameter("url (an https://aiqicha.baidu.com/company_detail_<pid> address)")
	}
	if _, err := aiqicha.ValidateCompanyURL(rawURL); err != nil {
		// 地址不合规是调用方改一下就能成功的事，所以给参数错误而不是抓取失败。
		return nil, &SkillError{Code: "INVALID_PARAMETER", Message: "invalid parameter url: " + err.Error()}
	}
	if s.capturer == nil {
		return nil, ErrCompanyPageFailed(browser.ErrNotConfigured)
	}
	status := s.capturer.Status()
	if !status.Available {
		return nil, ErrCompanyPageFailed(browser.ErrNotConfigured)
	}

	page, err := s.capturer.Capture(ctx, rawURL)
	if err != nil {
		return nil, ErrCompanyPageFailed(err)
	}
	company, err := aiqicha.Parse(page.HTML, page.URL)
	if err != nil {
		return nil, ErrCompanyPageFailed(err)
	}
	return company, nil
}

func (s *CompanyPageSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "fetch_company_page",
		Description: companyPageSkillDescription,
		Parameters: []ParameterSchema{
			{
				Name:        "url",
				Type:        "string",
				Description: "Aiqicha company detail page address, e.g. https://aiqicha.baidu.com/company_detail_66737550276977. Search, list and person pages are rejected: the search URL hits Baidu's slider captcha in headless mode",
				Required:    true,
				MinLength:   1,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "Public fields the company detail page embeds, read from the rendered DOM. An empty string means the page did not show that item (the page uses '-' as a placeholder), not that the fact does not exist. This is one page read at one point in time: updated_at is the page's own refresh time. Shareholders, key personnel, outbound investments and change history are behind click-only tabs and are intentionally absent",
			Required:    []string{"source_url", "pid", "name", "profile_url", "logged_in"},
			Properties: map[string]interface{}{
				"source_url":         scalarProp("string", "The URL that was captured, as passed in"),
				"profile_url":        scalarProp("string", "Canonical detail page address built from pid"),
				"pid":                scalarProp("string", "Aiqicha company id (the same one the URL carries)"),
				"name":               scalarProp("string", "Registered full company name"),
				"status":             scalarProp("string", "Business status as the page shows it, e.g. 开业/注销/吊销"),
				"unified_code":       scalarProp("string", "Unified social credit code"),
				"license_number":     scalarProp("string", "Business registration number"),
				"legal_person":       scalarProp("string", "Legal representative name"),
				"legal_person_title": scalarProp("string", "Role the page shows next to that person, usually 法定代表人"),
				"reg_capital":        scalarProp("string", "Registered capital exactly as the page renders it, including its own unit, e.g. 500,000万(元)"),
				"start_date":         scalarProp("string", "Establishment date, YYYY-MM-DD"),
				"industry":           scalarProp("string", "Top-level industry name"),
				"industry_path":      scalarProp("string", "Industry classification path from broadest to narrowest, joined with /"),
				"reg_addr":           scalarProp("string", "Registered address"),
				"scope":              scalarProp("string", "Business scope"),
				"telephone":          scalarProp("string", "Phone number the page lists; absent when the page shows no phone"),
				"email":              scalarProp("string", "Email the page lists; absent when the page shows none"),
				"website":            scalarProp("string", "Website the page lists; absent when the page shows none"),
				"introduction":       scalarProp("string", "Company introduction paragraph the page generates"),
				"beneficiary":        objectProp("Suspected ultimate beneficiary block. The page itself labels it 疑似, so treat it as the page's own claim, not a verified fact", []string{"name"}, map[string]interface{}{"name": scalarProp("string", "Name as shown, usually partially masked, e.g. 朱**"), "ratio": scalarProp("string", "Share ratio when the page shows one"), "note": scalarProp("string", "The page's own explanation of what this block means")}),
				"updated_at":         scalarProp("string", "When Aiqicha last refreshed this record, as the page reports it"),
				"logged_in":          scalarProp("boolean", "Whether the capture ran with a login session. Detail pages serve these fields publicly, so false does not mean the data is unusable; it only says the profile had no Aiqicha session at capture time"),
			},
		},
	}
}

func (s *CompanyPageSkill) IsEnabled() bool { return true }
