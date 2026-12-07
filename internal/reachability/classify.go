package reachability

import (
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// 页面类型判定用的模式。全部不区分大小写，匹配到的原文会原样写进 reason，
// 所以调用方永远能看到"凭什么这么判"。
var (
	apiDocTitlePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)swagger`),
		regexp.MustCompile(`(?i)redoc`),
		regexp.MustCompile(`(?i)openapi`),
		regexp.MustCompile(`接口文档`),
		regexp.MustCompile(`(?i)api documentation`),
		regexp.MustCompile(`(?i)api docs?\b`),
	}
	apiDocBodyPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)swagger-ui`),
		regexp.MustCompile(`(?i)redoc\.init`),
		regexp.MustCompile(`(?i)["']?openapi["']?\s*:\s*["']?3`),
	}
	loginTitlePatterns = []*regexp.Regexp{
		regexp.MustCompile(`登录`),
		regexp.MustCompile(`登陆`),
		regexp.MustCompile(`(?i)\blog ?in\b`),
		regexp.MustCompile(`(?i)sign ?in`),
		regexp.MustCompile(`统一认证`),
		regexp.MustCompile(`单点登录`),
		regexp.MustCompile(`(?i)\bsso\b`),
	}
	// 登录页的正文判定只认表单结构，不认"登录"这种裸词：很多门户首页都有
	// "登录"链接，但只有表单才说明这一页就是登录页。
	loginBodyPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)type\s*=\s*["']?password`),
		regexp.MustCompile(`(?i)name\s*=\s*["']?username`),
		regexp.MustCompile(`(?i)id\s*=\s*["']?username`),
		regexp.MustCompile(`忘记密码`),
		regexp.MustCompile(`找回密码`),
		regexp.MustCompile(`(?i)forgot password`),
	}
	adminTitlePatterns = []*regexp.Regexp{
		regexp.MustCompile(`管理后台`),
		regexp.MustCompile(`管理平台`),
		regexp.MustCompile(`控制台`),
		regexp.MustCompile(`(?i)\badmin\b`),
		regexp.MustCompile(`(?i)\bconsole\b`),
		regexp.MustCompile(`(?i)\bdashboard\b`),
	}
	titlePattern = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	spacePattern = regexp.MustCompile(`\s+`)
)

// classifyPage 从响应本身读出页面类型，并返回命中的原文。
//
// 顺序是刻意的：状态码先于内容，因为 404/5xx/403 上挂的往往是站点自己的错误页，
// 内容特征会把它们误导成 admin 或 login；登录先于管理后台，因为"XX管理后台登录"
// 这种标题真正的性质是登录页。
func classifyPage(status int, title, body string) (PageKind, string) {
	switch {
	case status == http.StatusNotFound:
		return PageNotFound, "HTTP 404"
	case status >= 500:
		return PageError, "HTTP " + strconv.Itoa(status)
	case status == http.StatusForbidden:
		return PageForbidden, "HTTP 403"
	case status == http.StatusUnauthorized:
		return PageLogin, "HTTP 401"
	}

	if matched := matchAny(title, apiDocTitlePatterns); matched != "" {
		return PageAPIDoc, "标题含 " + strconv.Quote(matched)
	}
	if matched := matchAny(body, apiDocBodyPatterns); matched != "" {
		return PageAPIDoc, "正文含 " + strconv.Quote(matched)
	}
	if matched := matchAny(title, loginTitlePatterns); matched != "" {
		return PageLogin, "标题含 " + strconv.Quote(matched)
	}
	if matched := matchAny(body, loginBodyPatterns); matched != "" {
		return PageLogin, "正文含 " + strconv.Quote(matched)
	}
	if matched := matchAny(title, adminTitlePatterns); matched != "" {
		return PageAdmin, "标题含 " + strconv.Quote(matched)
	}
	if title == "" && !looksLikeHTML(body) {
		return PageUnknown, "无标题且正文不是 HTML"
	}
	return PageNormal, ""
}

// matchAny 返回第一个命中的原文，全不命中返回空串。
func matchAny(text string, patterns []*regexp.Regexp) string {
	for _, pattern := range patterns {
		if matched := pattern.FindString(text); matched != "" {
			return matched
		}
	}
	return ""
}

// looksLikeHTML 只看开头一段，够判断"这是不是一个 HTML 页面"。
func looksLikeHTML(body string) bool {
	head := body
	if len(head) > 2048 {
		head = head[:2048]
	}
	lower := strings.ToLower(head)
	for _, marker := range []string{"<html", "<!doctype html", "<body", "<head", "<div", "<meta", "<span", "<script"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// extractTitle 取出 <title> 的文本：反转义实体、把空白压成单空格、按字符截断。
// 没有 title 标签就返回空串，不拿 h1 或 og:title 顶替——返回的必须是真的 title。
func extractTitle(body string) string {
	matched := titlePattern.FindStringSubmatch(body)
	if len(matched) < 2 {
		return ""
	}
	title := strings.TrimSpace(spacePattern.ReplaceAllString(html.UnescapeString(matched[1]), " "))
	runes := []rune(title)
	if len(runes) > titleLimit {
		title = string(runes[:titleLimit])
	}
	return title
}
