package aiqicha

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 搜索页（/s?q=<关键词>）是"按品牌词把一个家族找出来"的入口：搜简称比搜全称快得多，
// 一次能带出几十家同系公司，而公司详情页一次只回答一家。
//
// 为什么本包不抓搜索页：它在无头浏览器里必然撞上百度安全验证（滑块）。所以这里收的是
// 调用方用自己的浏览器能力取回来的页面内容——参考实现用的是 Chrome MCP
// （chrome_navigate 打开 /s?q=<关键词>，chrome_get_web_content 取渲染后的内容）。
// 这样 v2 既不需要登录态也不接触 Cookie，那个搜索请求根本不是它发的。
//
// 两种内容形态都认：页面内嵌的 window.pageData（有就用它，字段最全）与渲染后的文本。
// 文本形态按"一条记录 = 单位名 + 状态，后面几行是法定代表人/注册资本/..."的形状提取：
// 先找出所有"单位名"与"字段标签"的位置，再按位置从前往后扫一遍，谁在前谁先算——这样
// 页面给的是每字段一行的文本，还是整页没有一个换行的 textContent，都是同一条路径。
//
// 认不出条目时给 OutcomeNoEntries 而不是报错：空结果是不确定，不是"没有"。

const (
	// searchPath 是爱企查搜索页的路径形状：/s?q=<关键词>。
	searchPath = "/s"
	// maxJSONDepth 限制遍历内嵌 JSON 的深度。页面里还挂着前端自用的深层结构，企业
	// 条目都挂在浅层列表里，不需要一直往下翻。
	maxJSONDepth = 12
	// statusWindow 是单位名之后看多少字节找经营状态。页面把状态紧挨着名字放在一起。
	statusWindow = 12
	// maxNameRunes 是从后缀往前找名字起点的上限：再远就不是这家公司的名字了。
	maxNameRunes = 40
	// detailURLPrefix 是公司详情页地址的前缀，pid 接在后面。详情页解析拼 profile_url
	// 用的是同一个前缀，写一处免得两处各拼一次。
	detailURLPrefix = "https://aiqicha.baidu.com/company_detail_"
)

// 标记的种类：一条记录的开头，或一个字段标签。
const (
	markerName = iota
	markerLabel
)

// searchLabels 是搜索页每条记录里的标签与该填哪个字段。顺序即优先级：同一个字段只认
// 第一个命中的标签（"成立时间"与"成立日期"是同一个字段的两种写法）。
var searchLabels = []struct {
	field string
	label string
}{
	{"legal_person", "法定代表人"},
	{"reg_capital", "注册资本"},
	{"start_date", "成立时间"},
	{"start_date", "成立日期"},
	{"telephone", "电话"},
	{"email", "邮箱"},
	{"address", "地址"},
}

// searchValuePatterns 是标签后面那串值的形状。值先被截到"下一个标记之前"，再按这里的
// 形状取一次。形状取自参考实现在实测页面上用过的写法。
//
// 地址是唯一没有固定形状的一项，用的是"取到门牌号为止"：页面会把品牌、项目这类不成公
// 司的条目排在地址后面，而地址尾部（号/楼/室/层/栋/幢/单元/村/组）之后跟着的这一小段
// 允许有内容（"12号院3号楼"），再往后就不是地址了。地址里没有这些字时退回整段。
var searchValuePatterns = map[string]*regexp.Regexp{
	"legal_person": regexp.MustCompile(`^[\p{Han}·]{2,6}`),
	"reg_capital":  regexp.MustCompile(`^[\d,，.]+ ?万?[^\s]{0,8}`),
	"start_date":   regexp.MustCompile(`^\d{4}[-/.年]\d{1,2}[-/.月]\d{1,2}日?`),
	"telephone":    regexp.MustCompile(`^[\d+][\d+()（）\- ]{5,19}`),
	"email":        regexp.MustCompile(`^[\w.+-]+@[\w.\-]+`),
	"address":      regexp.MustCompile(`^[^\n]{0,40}?(?:号|楼|室|层|栋|幢|单元|村|组)(?:[^\s]{0,10})?`),
}

var (
	// companySuffixPattern 认"完整的单位名"的结尾。搜索页也会返回品牌、项目、人物这
	// 类条目，它们不是能拿去查备案的主体，所以只收带公司字样的名字。
	companySuffixPattern = regexp.MustCompile(`股份有限公司|有限责任公司|有限公司|分公司|子公司|集团|事务所`)
	// statusPattern 是名字后面那个经营状态。
	statusPattern = regexp.MustCompile(`开业|存续|在业|注销|吊销|迁出|撤销|停业|清算`)
	// scriptStylePattern 与 tagPattern 把 HTML 变成文本。
	scriptStylePattern = regexp.MustCompile(`(?is)<script\b.*?</script>|<style\b.*?</style>`)
	tagPattern         = regexp.MustCompile(`(?s)<[^>]*>`)
)

// 搜索页的两种内容形态，写进返回值让调用方知道这份名单是从哪读出来的。
const (
	capturedFromPageData = "page_data"
	capturedFromText     = "rendered_text"
)

// SearchHit 是搜索页上的一条企业条目。字段都是页面文本的原值（注册资本就照抄
// "1,000万(元)"），空串表示页面没有显示这一项。
type SearchHit struct {
	Name        string `json:"name"`
	Status      string `json:"status,omitempty"`
	LegalPerson string `json:"legal_person,omitempty"`
	RegCapital  string `json:"reg_capital,omitempty"`
	StartDate   string `json:"start_date,omitempty"`
	Telephone   string `json:"telephone,omitempty"`
	Email       string `json:"email,omitempty"`
	Address     string `json:"address,omitempty"`
	// PID 与 DetailURL 只在页面内嵌数据里带出来时才有：文本形态的搜索结果不保证带
	// pid，缺了就是缺了，不猜。
	PID       string `json:"pid,omitempty"`
	DetailURL string `json:"detail_url,omitempty"`
}

// BrandFamily 是一次品牌搜索的解析结果。它是线索，不是结论：命中按上游相关性排序，
// 名单里的公司是不是真的属于同一主体，要另找证据（同一法定代表人、同一邮箱后缀、
// 股权关系），caveats 把这件事说清楚。
type BrandFamily struct {
	SourceURL string `json:"source_url"`
	// Keyword 是从搜索页地址的 q 参数里读出来的关键词。
	Keyword string  `json:"keyword"`
	Outcome Outcome `json:"outcome"`
	// CapturedFrom 说明这份名单是从页面内嵌数据还是渲染文本里读出来的。
	CapturedFrom string `json:"captured_from"`
	// LoggedIn 来自页面内嵌数据的 isLogin，文本形态下恒为 false（文本里没有这个信息，
	// 不编）。它只说明这次渲染带没带登录态，不是数据可用的前提。
	LoggedIn bool        `json:"logged_in"`
	Hits     []SearchHit `json:"hits"`
	Caveats  []string    `json:"caveats"`
}

// ValidateSearchURL 只接受爱企查的搜索页地址 /s?q=<关键词>，并返回其中的关键词。
// 与详情页同理：抓取用的是调用方自己的登录态，所以边界必须是"只去我们要去的那个页面"，
// 而不是拿登录态去逛任意站点。
func ValidateSearchURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("搜索页地址是空的：把抓下来那一页的地址一起交进来，用它做这份名单的来源")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("目标 %q 不是合法 URL：%w", raw, err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", fmt.Errorf("目标 %q 的协议是 %q：只解析 http/https", raw, parsed.Scheme)
	}
	if host := strings.ToLower(parsed.Hostname()); host != "aiqicha.baidu.com" {
		return "", fmt.Errorf("目标主机是 %q：这个工具只解析爱企查的搜索页（aiqicha.baidu.com），不做通用网页解析", parsed.Hostname())
	}
	if strings.TrimRight(parsed.Path, "/") != searchPath {
		return "", fmt.Errorf("目标路径是 %q：只解析搜索页 /s?q=<关键词>（公司详情页请用 fetch_company_page）", parsed.Path)
	}
	keyword := strings.TrimSpace(parsed.Query().Get("q"))
	if keyword == "" {
		return "", fmt.Errorf("搜索页 %q 里没有 q 参数：没有关键词就说不清这份名单是对什么词搜出来的", trimmed)
	}
	return keyword, nil
}

// ParseSearch 从搜索页的内容里读出一份企业名单。content 是页面渲染后的内容（HTML 或
// 文本都行），sourceURL 是抓这一页时的地址：它用来回显来源、读出关键词并校验目标。
func ParseSearch(content, sourceURL string) (*BrandFamily, error) {
	keyword, err := ValidateSearchURL(sourceURL)
	if err != nil {
		return nil, &ExtractionError{Outcome: OutcomeNoEntries, Reason: err.Error()}
	}
	if strings.TrimSpace(content) == "" {
		return nil, &ExtractionError{
			Outcome: OutcomeNoEntries,
			Reason:  "页面内容是空的：先用本机已登录的可见浏览器把这个搜索页渲染出来，把它的内容（Chrome MCP 的 chrome_get_web_content 返回值即可）一起交进来",
		}
	}

	family := &BrandFamily{
		SourceURL:    strings.TrimSpace(sourceURL),
		Keyword:      keyword,
		CapturedFrom: capturedFromPageData,
		Caveats:      searchCaveats(),
	}
	if raw, err := extractPageData(content); err == nil {
		var data pageData
		if json.Unmarshal(raw, &data) == nil {
			family.LoggedIn = data.IsLogin == 1
		}
		family.Hits = dedupeHits(hitsFromJSON(raw))
	}
	if len(family.Hits) == 0 {
		family.CapturedFrom = capturedFromText
		family.Hits = dedupeHits(hitsFromText(plainText(content)))
	}
	if len(family.Hits) == 0 {
		if marker := antiBotEvidence(content); marker != "" {
			return nil, &ExtractionError{
				Outcome: OutcomeAntiBot,
				Reason: fmt.Sprintf("页面是百度安全验证（命中 %q），不是搜索结果：这次抓取没有带登录态，或者用的是无头浏览器。"+
					"用 Chrome MCP 在已登录的可见浏览器里重新打开 %s，把 chrome_get_web_content 的内容交进来", marker, family.SourceURL),
			}
		}
		family.Outcome = OutcomeNoEntries
		return family, nil
	}
	family.Outcome = OutcomeOK
	return family, nil
}

// searchCaveats 是固定的不确定性声明。它必须跟着名单一起交出去：命中的是"名字里有这
// 个词的公司"，不是"属于同一主体的公司"。
func searchCaveats() []string {
	return []string{
		"These are fuzzy search hits ranked by relevance, not a shareholding tree: a brand keyword also pulls in unrelated companies that happen to share those words. Treat the list as candidates and confirm membership with separate evidence (same legal representative, same email domain, an actual equity relation) before calling these one group.",
		"Only entries whose name carries a company form (有限公司 / 股份有限公司 / 分公司 / 集团 / 事务所) are returned; brand, project and person entries on the same page are dropped because they are not queryable subjects.",
		"An empty list means the page carried no recognizable entry. That is uncertainty, not absence: it can be a genuine no-match, a page whose layout changed, or a capture that came back before the list finished rendering. A captcha is reported separately as outcome=anti_bot.",
		"Field values are copied verbatim from the page, including its own units (注册资本 '1,000万(元)'). A blank field means the page did not show it - the page uses '-' as a placeholder - not that the fact does not exist.",
	}
}

// hitsFromJSON 在页面内嵌数据里找出所有企业记录。搜索页的记录形状与详情页的 result 块
// 同源（entName / pid / openStatus / legalPerson / ...），所以认的是同一批键名；容器路径
// 不固定，因此按结构遍历而不是写死一条路径。
func hitsFromJSON(raw []byte) []SearchHit {
	var document interface{}
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil
	}
	hits := make([]SearchHit, 0, 8)
	collectHits(document, &hits, 0)
	return hits
}

func collectHits(node interface{}, hits *[]SearchHit, depth int) {
	if depth > maxJSONDepth {
		return
	}
	switch value := node.(type) {
	case []interface{}:
		for _, item := range value {
			collectHits(item, hits, depth+1)
		}
	case map[string]interface{}:
		if hit, ok := hitFromMap(value); ok {
			// 命中即停：一条记录里不会再套着另一家企业记录。
			*hits = append(*hits, hit)
			return
		}
		for _, item := range value {
			collectHits(item, hits, depth+1)
		}
	}
}

// hitFromMap 从内嵌数据的一条记录里取企业字段。名字里没有公司字样的一律不收，理由与
// 文本形态相同。
func hitFromMap(row map[string]interface{}) (SearchHit, bool) {
	name := stringField(row, "entName", "ent_name", "ENTNAME")
	if strings.TrimSpace(name) == "" || !companySuffixPattern.MatchString(name) {
		return SearchHit{}, false
	}
	hit := SearchHit{
		Name:        clean(name),
		Status:      clean(stringField(row, "openStatus", "entStatus", "status")),
		LegalPerson: clean(stringField(row, "legalPerson")),
		RegCapital:  clean(stringField(row, "regCapital")),
		StartDate:   clean(stringField(row, "startDate", "esDate", "openTime")),
		Telephone:   clean(stringField(row, "telephone", "tel")),
		Email:       clean(stringField(row, "email")),
		Address:     clean(stringField(row, "regAddr", "address")),
		PID:         strings.TrimSpace(stringField(row, "pid")),
	}
	if hit.PID != "" {
		hit.DetailURL = detailURLPrefix + hit.PID
	}
	return hit, true
}

// stringField 按顺序取第一个非空的字符串字段。值不是字符串时跳过：上游同一个键偶尔会
// 给出数字或对象，那不是我们要的东西。
func stringField(row map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		value, ok := row[key].(string)
		if !ok {
			continue
		}
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// searchMarker 是文本里一个"有形状"的位置：一条记录的开头（单位名），或一个字段标签。
// position 到 end 是这段文字在原文里的范围，后面按位置扫的时候要用它划边界。
type searchMarker struct {
	position int
	end      int
	kind     int
	field    string
	label    string
	name     string
	status   string
}

// hitsFromText 按位置扫一遍，把"单位名 + 若干字段"拼成记录。nameMarkers 与 labelMarkers
// 各自先算出来，扫的时候谁在前面谁先算：单位名开一条新记录，标签填进当前这条记录。
func hitsFromText(text string) []SearchHit {
	names := nameMarkers(text)
	markers := mergeMarkers(names, labelMarkers(text, names))
	hits := make([]SearchHit, 0, 8)
	current := -1
	for index, marker := range markers {
		if marker.kind == markerName {
			hits = append(hits, SearchHit{Name: marker.name, Status: marker.status})
			current = len(hits) - 1
			continue
		}
		if current < 0 {
			// 标签出现在第一条记录之前：它不属于任何一条记录，丢掉。
			continue
		}
		if value := markerValue(text, markers, index); value != "" {
			assignField(&hits[current], marker.field, value)
		}
	}
	return hits
}

// nameMarkers 找出所有的单位名。单位名的结尾是公司字样，起点则要往前找：从后缀往前
// 一直走名字里会出现的字符，走到空白、标点或已经走了 maxNameRunes 个字符为止。
// 页面用空格把上一条记录的字段值与下一条记录的名字分开，所以这一步通常就停在空格上。
func nameMarkers(text string) []searchMarker {
	spans := companySuffixPattern.FindAllStringIndex(text, -1)
	markers := make([]searchMarker, 0, len(spans))
	for _, span := range spans {
		start := nameStart(text, span[0])
		name := clean(strings.TrimSpace(text[start:span[1]]))
		if len(name) <= span[1]-span[0] {
			// 整段只有"有限公司"这几个字：名字那一段不在文本里，不认。
			continue
		}
		rest := text[span[1]:]
		if len(rest) > statusWindow {
			rest = rest[:statusWindow]
		}
		markers = append(markers, searchMarker{
			position: start,
			end:      span[1],
			kind:     markerName,
			name:     name,
			status:   statusPattern.FindString(rest),
		})
	}
	return dropOverlappingNames(markers)
}

// nameStart 从后缀往前找名字的起点。名字里会出现的字符之外的任何东西都是边界。
func nameStart(text string, suffixStart int) int {
	start := suffixStart
	runes := 0
	for index := suffixStart; index > 0 && runes < maxNameRunes; {
		character, size := utf8.DecodeLastRuneInString(text[:index])
		if !isNameRune(character) {
			break
		}
		index -= size
		start = index
		runes++
	}
	return start
}

// isNameRune 判断一个字符会不会出现在单位名里。多余的字符（空白、冒号、逗号）都是
// 边界，所以这里宁可窄一点。
func isNameRune(character rune) bool {
	switch character {
	case '（', '）', '(', ')', '·', '&', '＆':
		return true
	}
	return unicode.IsLetter(character) || unicode.IsDigit(character)
}

// dropOverlappingNames 丢掉互相重叠的候选。"XX有限公司分公司"这种写法会让后缀匹配两次
// （"有限公司"一次、"分公司"一次），往前找名字时后面的那次会把整段都框进去；保留先出现
// 且范围最长的那一个。
func dropOverlappingNames(markers []searchMarker) []searchMarker {
	unique := make([]searchMarker, 0, len(markers))
	for _, marker := range markers {
		if len(unique) > 0 {
			last := unique[len(unique)-1]
			if marker.position < last.end {
				if marker.end <= last.end {
					continue
				}
				// 后一个框得更长：换掉前一个。
				unique[len(unique)-1] = marker
				continue
			}
		}
		unique = append(unique, marker)
	}
	return unique
}

// labelMarkers 找出所有字段标签的位置，按位置排好序。落在单位名里面的不算：名字里
// 恰好带这些字的时候，标签是名字的一部分。
func labelMarkers(text string, names []searchMarker) []searchMarker {
	markers := make([]searchMarker, 0, 16)
	for _, candidate := range searchLabels {
		offset := 0
		for {
			index := strings.Index(text[offset:], candidate.label)
			if index < 0 {
				break
			}
			position := offset + index
			offset = position + len(candidate.label)
			if insideNames(position, names) {
				continue
			}
			markers = append(markers, searchMarker{
				position: position,
				end:      offset,
				kind:     markerLabel,
				field:    candidate.field,
				label:    candidate.label,
			})
		}
	}
	// 一个字段的全部出现位置是先按字段收集的，合扫描线之前要按位置排一次。
	sort.SliceStable(markers, func(first, second int) bool {
		return markers[first].position < markers[second].position
	})
	return markers
}

func insideNames(position int, names []searchMarker) bool {
	for _, name := range names {
		if position >= name.position && position < name.end {
			return true
		}
	}
	return false
}

// mergeMarkers 把两组标记按位置合成一条扫描线。位置相同的情况不会出现：落进单位名里的
// 标签已经被剔掉了。
func mergeMarkers(names, labels []searchMarker) []searchMarker {
	merged := make([]searchMarker, 0, len(names)+len(labels))
	nameIndex, labelIndex := 0, 0
	for nameIndex < len(names) || labelIndex < len(labels) {
		if labelIndex >= len(labels) || (nameIndex < len(names) && names[nameIndex].position < labels[labelIndex].position) {
			merged = append(merged, names[nameIndex])
			nameIndex++
			continue
		}
		merged = append(merged, labels[labelIndex])
		labelIndex++
	}
	return merged
}

// markerValue 取一个标签后面的值。值先被截到"下一个标记之前"，再截到本行行尾——这样
// 下一条记录的名字不会被这一条的值吃进来，标签后面没有值时也返回空串而不是顺走别人的
// 名字。
func markerValue(text string, markers []searchMarker, index int) string {
	marker := markers[index]
	start := len(strings.TrimLeft(text[marker.end:], "：:　 ")) // 值之前可能有冒号与空格
	start = len(text) - start
	end := len(text)
	if index+1 < len(markers) {
		end = markers[index+1].position
	}
	if lineEnd := strings.IndexByte(text[start:], '\n'); lineEnd >= 0 && start+lineEnd < end {
		end = start + lineEnd
	}
	if start >= end {
		return ""
	}
	span := text[start:end]
	if pattern, ok := searchValuePatterns[marker.field]; ok {
		if value := pattern.FindString(span); value != "" {
			return clean(value)
		}
		if marker.field != "address" {
			// 形状对不上：这一项页面给的不是值（比如占位符），宁可留空也不照抄一串
			// 看着不像值的东西。
			return ""
		}
	}
	// 只有地址会走到这里：它的形状认不出来时退回截出来的一整段。
	return clean(strings.TrimSpace(span))
}

// assignField 填一个字段，已有的值不覆盖：同一个字段在页面上出现两次时，第一处才是这
// 条记录的字段值。
func assignField(hit *SearchHit, field, value string) {
	switch field {
	case "legal_person":
		if hit.LegalPerson == "" {
			hit.LegalPerson = value
		}
	case "reg_capital":
		if hit.RegCapital == "" {
			hit.RegCapital = value
		}
	case "start_date":
		if hit.StartDate == "" {
			hit.StartDate = value
		}
	case "telephone":
		if hit.Telephone == "" {
			hit.Telephone = value
		}
	case "email":
		if hit.Email == "" {
			hit.Email = value
		}
	case "address":
		if hit.Address == "" {
			hit.Address = value
		}
	}
}

// plainText 把 HTML 变成文本：先丢 script/style，再让每个标签断行，最后反转义实体。
// 内容本来就是文本时原样返回，免得把正文里的 "<" 当成标签。
func plainText(content string) string {
	if !looksLikeHTML(content) {
		return content
	}
	text := scriptStylePattern.ReplaceAllString(content, "\n")
	text = tagPattern.ReplaceAllString(text, "\n")
	return html.UnescapeString(text)
}

// looksLikeHTML 只看开头一段：整页 HTML 的标签一定在前面，而搜索结果的纯文本里不会
// 出现这些标记。
func looksLikeHTML(content string) bool {
	head := content
	if len(head) > 4096 {
		head = head[:4096]
	}
	lowered := strings.ToLower(head)
	for _, marker := range []string{"<!doctype html", "<html", "<body", "<div", "<span", "<table", "<a "} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}

// dedupeHits 按单位名去重，保留先出现的那条：同一家公司在页面上出现两次时，先出现的
// 那条字段更全。
func dedupeHits(hits []SearchHit) []SearchHit {
	seen := make(map[string]struct{}, len(hits))
	unique := make([]SearchHit, 0, len(hits))
	for _, hit := range hits {
		key := strings.TrimSpace(hit.Name)
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, hit)
	}
	return unique
}
