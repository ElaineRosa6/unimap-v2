// Package aiqicha 解析爱企查公司详情页自带的公开结构化数据。
//
// 为什么是解析页面而不是调接口：爱企查的搜索接口在 headless 下必然触发百度安全验证
// （滑块），而公司详情页可以直接渲染出来，页面里内嵌一份 window.pageData，它的 result
// 块就是结构化的工商基本信息（企业全称、统一社会信用代码、法定代表人、注册资本、
// 成立日期、经营状态、注册地址、经营范围、行业分类、电话邮箱官网、企业简介、最终
// 受益人）。本包只读这份内嵌数据：不点页签、不发额外请求，所以也拿不到页签后面的
// 数据——股东、主要人员、对外投资、变更记录都在页签里，只有点击才发 XHR，本包不做。
//
// 本包不发任何 HTTP 请求，也不接触 Cookie：页面由 internal/browser 用已经登录过的
// 浏览器 profile 渲染后交进来，凭据始终留在浏览器里。
package aiqicha

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// 页面里内嵌数据的定位标记。实测写法是 `window.pageData = {...}`，等号两侧的空格
// 不保证，所以用正则匹配前缀，再按括号配平扫描 JSON 本体。
var pageDataMarker = regexp.MustCompile(`window\.pageData\s*=\s*`)

// companyDetailPath 是公司详情页的路径形状：/company_detail_<pid>。
var companyDetailPath = regexp.MustCompile(`^/company_detail_([A-Za-z0-9_-]+)/?$`)

// antiBotMarkers 是"这不是公司详情页"的证据。命中时直接给出可照着改的结论，而不是
// 回一句"解析失败"。
var antiBotMarkers = []string{"百度安全验证", "请完成下方验证", "wappass.baidu.com/static/captcha"}

// Outcome 是解析的判定。它把"页面不是我们要的那种"与"页面是，但数据不完整"分开：
// 前者要换 URL 或换个做法，后者只是这家企业这一项没有公开数据。
type Outcome string

const (
	// OutcomeOK 拿到了公司详情数据。
	OutcomeOK Outcome = "ok"
	// OutcomeNoPageData 页面里没有 window.pageData：多半是安全验证页、登录页，或者
	// 抓错了地址。
	OutcomeNoPageData Outcome = "no_page_data"
	// OutcomeNotCompanyDetail 有 pageData 但没有公司详情块：抓的不是公司详情页。
	OutcomeNotCompanyDetail Outcome = "not_company_detail"
	// OutcomeAntiBot 页面是百度安全验证（滑块），不是我们要的那种页面。
	OutcomeAntiBot Outcome = "anti_bot"
	// OutcomeNoEntries 页面解析通了，但里面没有能认出来的企业条目：可能是真的没有
	// 匹配，也可能是版面变了，这两种在返回值层面分不开。
	OutcomeNoEntries Outcome = "no_entries"
)

// ExtractionError 说明为什么这次没解析出公司数据。Outcome 是机器可读的判定，
// Reason 是给人看的、能照着改的说明。
type ExtractionError struct {
	Outcome Outcome
	Reason  string
}

func (e *ExtractionError) Error() string { return e.Reason }

// OutcomeOf 取一个错误的判定；不是 ExtractionError 时返回空串。
func OutcomeOf(err error) Outcome {
	var extraction *ExtractionError
	if errors.As(err, &extraction) {
		return extraction.Outcome
	}
	return ""
}

// Beneficiary 是页面标出的最终受益人（疑似）。爱企查自己写明这是"疑似"，本包照抄
// 这个名字和说明，不替它下结论。
type Beneficiary struct {
	Name  string `json:"name"`
	Ratio string `json:"ratio,omitempty"`
	Note  string `json:"note,omitempty"`
}

// Company 是一家公司在详情页上公开的结构化字段。空串表示页面上没有这一项（或者页面
// 用 "-" 占位），不代表这一项不存在于现实里。
type Company struct {
	SourceURL string `json:"source_url"`
	PID       string `json:"pid"`
	Name      string `json:"name"`
	Status    string `json:"status,omitempty"`
	// ProfileURL 是按 pid 拼出来的规范详情页地址，便于把 pid 和 URL 对上。
	ProfileURL       string       `json:"profile_url,omitempty"`
	UnifiedCode      string       `json:"unified_code,omitempty"`
	LicenseNumber    string       `json:"license_number,omitempty"`
	LegalPerson      string       `json:"legal_person,omitempty"`
	LegalPersonTitle string       `json:"legal_person_title,omitempty"`
	RegCapital       string       `json:"reg_capital,omitempty"`
	StartDate        string       `json:"start_date,omitempty"`
	Industry         string       `json:"industry,omitempty"`
	IndustryPath     string       `json:"industry_path,omitempty"`
	RegAddr          string       `json:"reg_addr,omitempty"`
	Scope            string       `json:"scope,omitempty"`
	Telephone        string       `json:"telephone,omitempty"`
	Email            string       `json:"email,omitempty"`
	Website          string       `json:"website,omitempty"`
	Introduction     string       `json:"introduction,omitempty"`
	Beneficiary      *Beneficiary `json:"beneficiary,omitempty"`
	UpdatedAt        string       `json:"updated_at,omitempty"`
	// LoggedIn 来自页面的 isLogin：它只说明这次渲染带了登录态，不是数据可用的前提
	// ——公司详情页的这批字段是公开数据，匿名访问也能看到。
	LoggedIn bool `json:"logged_in"`
}

// Parse 从渲染后的 DOM 里取公司详情。sourceURL 只用于回显来源与校验 pid 是否对得上。
func Parse(html string, sourceURL string) (*Company, error) {
	if strings.TrimSpace(html) == "" {
		return nil, &ExtractionError{Outcome: OutcomeNoPageData, Reason: "页面内容为空：先确认浏览器抓取拿到了 DOM"}
	}
	raw, err := extractPageData(html)
	if err != nil {
		if marker := antiBotEvidence(html); marker != "" {
			return nil, &ExtractionError{
				Outcome: OutcomeNoPageData,
				Reason: fmt.Sprintf("页面是百度安全验证（命中 %q），不是公司详情页；"+
					"实测搜索接口 /s?q= 在 headless 下必然如此，请改用 /company_detail_<pid> 详情页地址", marker),
			}
		}
		return nil, err
	}

	var data pageData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, &ExtractionError{Outcome: OutcomeNoPageData, Reason: fmt.Sprintf("window.pageData 不是合法 JSON：%v", err)}
	}
	if data.Result == nil || strings.TrimSpace(data.Result.PID) == "" {
		return nil, &ExtractionError{
			Outcome: OutcomeNotCompanyDetail,
			Reason:  "页面里有 window.pageData，但没有公司详情块（result.pid 为空）：这不是公司详情页，换 /company_detail_<pid> 地址再试",
		}
	}
	return data.Result.company(sourceURL, data.IsLogin == 1), nil
}

// ValidateCompanyURL 只接受爱企查的公司详情页地址，并返回其中的 pid。抓取用的是
// 本机已登录的浏览器 profile，所以这个边界是"只去我们明确要去的那个页面"，而不是
// 拿登录态去逛任意站点。
func ValidateCompanyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("目标 %q 不是合法 URL：%w", raw, err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", fmt.Errorf("目标 %q 的协议是 %q：只抓 http/https", raw, parsed.Scheme)
	}
	if host := strings.ToLower(parsed.Hostname()); host != "aiqicha.baidu.com" {
		return "", fmt.Errorf("目标主机是 %q：这个工具只解析爱企查公司详情页（aiqicha.baidu.com），不做通用网页抓取", parsed.Hostname())
	}
	matches := companyDetailPath.FindStringSubmatch(parsed.Path)
	if matches == nil {
		return "", fmt.Errorf("目标路径是 %q：只解析公司详情页 /company_detail_<pid>；搜索页 /s?q= 在 headless 下会撞上百度安全验证", parsed.Path)
	}
	return matches[1], nil
}

// extractPageData 从 HTML 里切出 window.pageData 的 JSON 本体。用括号配平而不是
// 正则，因为 JSON 里会合法地出现 } 和 {（字符串里、嵌套对象里都有）。
func extractPageData(html string) (json.RawMessage, error) {
	location := pageDataMarker.FindStringIndex(html)
	if location == nil {
		return nil, &ExtractionError{Outcome: OutcomeNoPageData, Reason: "页面里没有 window.pageData：抓到的不是爱企查公司详情页"}
	}
	start := strings.IndexAny(html[location[1]:], "{[")
	if start < 0 {
		return nil, &ExtractionError{Outcome: OutcomeNoPageData, Reason: "window.pageData 后面没有 JSON 本体"}
	}
	start += location[1]

	depth := 0
	inString := false
	escaped := false
	for index := start; index < len(html); index++ {
		character := html[index]
		if inString {
			switch {
			case escaped:
				escaped = false
			case character == '\\':
				escaped = true
			case character == '"':
				inString = false
			}
			continue
		}
		switch character {
		case '"':
			inString = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return json.RawMessage(html[start : index+1]), nil
			}
		}
	}
	return nil, &ExtractionError{Outcome: OutcomeNoPageData, Reason: "window.pageData 的 JSON 没有配对结束：页面可能被截断了"}
}

// antiBotEvidence 返回命中的反爬标记，没命中就返回空串。
func antiBotEvidence(html string) string {
	for _, marker := range antiBotMarkers {
		if strings.Contains(html, marker) {
			return marker
		}
	}
	return ""
}

// pageData 只声明本包用到的字段：页面里还有大量前端自用字段，声明它们没有意义。
type pageData struct {
	IsLogin int         `json:"isLogin"`
	Result  *pageResult `json:"result"`
}

type pageResult struct {
	PID           string `json:"pid"`
	EntName       string `json:"entName"`
	OpenStatus    string `json:"openStatus"`
	UnifiedCode   string `json:"unifiedCode"`
	LicenseNumber string `json:"licenseNumber"`
	LegalPerson   string `json:"legalPerson"`
	PersonTitle   string `json:"personTitle"`
	RegCapital    string `json:"regCapital"`
	StartDate     string `json:"startDate"`
	Industry      string `json:"industry"`
	IndustryMore  struct {
		IndustryCode1 string `json:"industryCode1"`
		IndustryCode2 string `json:"industryCode2"`
		IndustryCode3 string `json:"industryCode3"`
		IndustryCode4 string `json:"industryCode4"`
		IndustryNum   string `json:"industryNum"`
	} `json:"industryMore"`
	RegAddr     string   `json:"regAddr"`
	Scope       string   `json:"scope"`
	Telephone   string   `json:"telephone"`
	Email       string   `json:"email"`
	Website     string   `json:"website"`
	Describe    string   `json:"describe"`
	RefreshTime string   `json:"refreshTime"`
	Suspect     *suspect `json:"suspectholder"`
}

// suspect 是页面上的"最终受益人"块。爱企查自己用 titleText 标明这是疑似结论。
type suspect struct {
	TitleText string `json:"titleText"`
	Name      string `json:"name"`
	Ratio     string `json:"ratio"`
	Tip       string `json:"tip"`
}

// company 把页面字段映射成对外的结果。空值统一成空串：页面上用 "-" 占位表示没有数据。
func (r *pageResult) company(sourceURL string, loggedIn bool) *Company {
	company := &Company{
		SourceURL:        sourceURL,
		PID:              r.PID,
		Name:             r.EntName,
		ProfileURL:       detailURLPrefix + r.PID,
		Status:           clean(r.OpenStatus),
		UnifiedCode:      clean(r.UnifiedCode),
		LicenseNumber:    clean(r.LicenseNumber),
		LegalPerson:      clean(r.LegalPerson),
		LegalPersonTitle: clean(r.PersonTitle),
		RegCapital:       clean(r.RegCapital),
		StartDate:        clean(r.StartDate),
		Industry:         clean(r.Industry),
		IndustryPath:     industryPath(r.IndustryMore.IndustryCode1, r.IndustryMore.IndustryCode2, r.IndustryMore.IndustryCode3, r.IndustryMore.IndustryCode4),
		RegAddr:          clean(r.RegAddr),
		Scope:            clean(r.Scope),
		Telephone:        clean(r.Telephone),
		Email:            clean(r.Email),
		Website:          clean(r.Website),
		Introduction:     clean(r.Describe),
		UpdatedAt:        clean(r.RefreshTime),
		LoggedIn:         loggedIn,
	}
	if r.Suspect != nil && clean(r.Suspect.Name) != "" {
		company.Beneficiary = &Beneficiary{
			Name:  clean(r.Suspect.Name),
			Ratio: clean(r.Suspect.Ratio),
			Note:  clean(r.Suspect.Tip),
		}
	}
	return company
}

// industryPath 拼国标行业分类的四级路径。页面给的层级是从粗到细，逐级拼接。
func industryPath(levels ...string) string {
	parts := make([]string, 0, len(levels))
	for _, level := range levels {
		if value := clean(level); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " / ")
}

// clean 把页面上的占位符（-、--、空串）统一成空值。
func clean(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "-" || trimmed == "--" || trimmed == "—" {
		return ""
	}
	return trimmed
}
