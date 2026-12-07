package recon

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// SubjectStatus 说明一个种子能不能进入查询阶段。
type SubjectStatus string

const (
	// SubjectReady 表示这是已确认的完整单位名或根域名，可以直接查。
	SubjectReady SubjectStatus = "ready"
	// SubjectNeedsResolution 表示种子还不能查：只有一个品牌简称，或缺域名、
	// 域名写法不完整。上游是字符精确匹配，"腾讯"这种简称查不出东西；把它当成
	// "没有备案"是错的，所以这里不查询、原样返回并说明缺什么。
	SubjectNeedsResolution SubjectStatus = "needs_resolution"
)

// SubjectInput 是调用方给出的一个种子。字段全部可选，但至少要给完整单位名或根域名
// 之一，否则这个种子就是 needs_resolution。
type SubjectInput struct {
	UnitName   string `json:"unit_name,omitempty"`
	RootDomain string `json:"root_domain,omitempty"`
	Licence    string `json:"licence,omitempty"`
	// Relation 与 Stake 是原值：外部名单里的"完整/控股/参股、持股比例"，或股权穿透
	// 写下的"对外投资/股东、上游给的比例"。这里不做归一化，"51%" 和 ">51%" 保持各写
	// 各的，也不因为比例就把主体塞进授权范围。
	Relation string `json:"relation,omitempty"`
	Stake    string `json:"stake,omitempty"`
	// Source 是这份种子的来源标识（external_list / caller_input / icp 等），
	// SourceRef 指向来源本身（名单文件名、URL 或备注）。ProvidedAt 用指针：
	// time.Time 的 omitempty 不生效，值类型会把零值 "0001-01-01T00:00:00Z"
	// 泄漏给调用方，读起来像"创世纪"而不是"没有时间"。
	Source     string     `json:"source,omitempty"`
	SourceRef  string     `json:"source_ref,omitempty"`
	ProvidedAt *time.Time `json:"provided_at,omitempty"`
}

// Subject 是归一化后的种子，带是否可查的判定与原因。
type Subject struct {
	SubjectInput
	Index  int           `json:"index"`
	Status SubjectStatus `json:"status"`
	Reason string        `json:"reason,omitempty"`
}

// Key 是种子在证据里的标识：有域名用域名，否则用单位名，再否则用备案号
// （名单里只带备案号的种子就是最后这种，标识不能是空字符串）。
func (s Subject) Key() string {
	if s.RootDomain != "" {
		return s.RootDomain
	}
	if s.UnitName != "" {
		return s.UnitName
	}
	return strings.TrimSpace(s.Licence)
}

// SubjectInputsFromRequest 把一次请求里的三种输入形态合并成有序的种子列表：
// 显式 subjects 在前（外部名单优先），然后是 unit_names 与 root_domains 简写，
// 最后是 keyword（只有简称时用的形态，必然 needs_resolution）。
func SubjectInputsFromRequest(req Request) ([]SubjectInput, error) {
	inputs := make([]SubjectInput, 0, len(req.Subjects)+len(req.UnitNames)+len(req.RootDomains)+1)
	inputs = append(inputs, req.Subjects...)
	for _, name := range req.UnitNames {
		inputs = append(inputs, SubjectInput{UnitName: strings.TrimSpace(name), Source: SourceCallerInput})
	}
	for _, domain := range req.RootDomains {
		inputs = append(inputs, SubjectInput{RootDomain: strings.TrimSpace(domain), Source: SourceCallerInput})
	}
	if text := strings.TrimSpace(req.SubjectList); text != "" {
		parsed, err := ParseSubjectList([]byte(text), req.SubjectListFormat)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, parsed...)
	}
	return inputs, nil
}

// SourceCallerInput / SourceCallerKeyword / SourceExternalList 是种子的来源标识。
const (
	SourceCallerInput   = "caller_input"
	SourceCallerKeyword = "caller_keyword"
	SourceExternalList  = "external_list"
	SourceICP           = "icp"
	SourceFengniao      = "fengniao"
	SourceCertificate   = "certificate_transparency"
	// SourceEngineFeedback 标记回灌种子：它不是调用方给的，也不是 ICP/股权阶段发的，
	// 而是上一轮引擎结果里冒出来的根域名。分开记是为了让产出一眼看得出哪些种子是
	// 推断来的，而不是把"调用方要查的"和"顺着结果摸到的"混成一类。
	SourceEngineFeedback = "engine_feedback"
)

// RelationInvestment / RelationShareholder 是股权穿透写进关系与种子的两个取值。它们
// 用的是上游维度的说法（对外投资、股东），不在这里把它们归并成"控股/参股"：比例只有
// 上游知道，归并会把"持股 3%"和"控股 51%"说成同一件事。
const (
	RelationInvestment  = "对外投资"
	RelationShareholder = "股东"
)

// PrepareSubjects 归一化种子并判定可查性，返回种子与被上限丢掉的数量。keyword
// 形态（只有品牌简称）永远 needs_resolution：这不是"查过但没结果"，而是"还没到
// 能查的程度"。
func PrepareSubjects(inputs []SubjectInput, keyword string, maxSubjects int) ([]Subject, int) {
	subjects := make([]Subject, 0, len(inputs))
	for index, input := range inputs {
		subject := Subject{SubjectInput: input, Index: index}
		subject.UnitName = strings.TrimSpace(subject.UnitName)
		subject.RootDomain = strings.TrimSpace(subject.RootDomain)
		if subject.Source == "" {
			subject.Source = SourceCallerInput
		}
		if subject.RootDomain != "" {
			normalized, err := NormalizeRootDomain(subject.RootDomain)
			if err != nil {
				// 域名写法有问题时不要丢掉整条种子：单位名还在，照样能查 ICP。
				if subject.UnitName == "" {
					subject.Status = SubjectNeedsResolution
					subject.Reason = fmt.Sprintf("root domain %q cannot be used: %v", subject.RootDomain, err)
					subject.RootDomain = ""
					subjects = append(subjects, subject)
					continue
				}
				subject.RootDomain = ""
			} else {
				subject.RootDomain = normalized
			}
		}
		if subject.UnitName == "" && subject.RootDomain == "" && strings.TrimSpace(subject.Licence) == "" {
			subject.Status = SubjectNeedsResolution
			subject.Reason = "subject has no unit_name, root_domain, or licence"
			subjects = append(subjects, subject)
			continue
		}
		subject.Status = SubjectReady
		subjects = append(subjects, subject)
	}
	if keyword != "" {
		subjects = append(subjects, Subject{
			SubjectInput: SubjectInput{UnitName: strings.TrimSpace(keyword), Source: SourceCallerKeyword},
			Index:        len(subjects),
			Status:       SubjectNeedsResolution,
			Reason:       brandKeywordReason,
		})
	}
	dropped := 0
	if maxSubjects > 0 && len(subjects) > maxSubjects {
		dropped = len(subjects) - maxSubjects
		subjects = subjects[:maxSubjects]
	}
	return subjects, dropped
}

const brandKeywordReason = "only a brand or short name was given; the ICP upstream matches character-exactly, so 腾讯 on its own returns nothing. Pass a complete registered company name (e.g. 深圳市腾讯计算机系统有限公司) or a root domain instead. This subject was not queried: this is not an empty result"

// twoPartSuffixes 是常见两段式公共后缀。v1 与 v2 都没有引入公共后缀表，
// 所以这里只覆盖实际会遇到的一小部分；不在表里的一律按最后两段取根域，
// 结果会写进返回值的 notes，不假装这是权威判定。
var twoPartSuffixes = map[string]bool{
	"com.cn": true, "net.cn": true, "org.cn": true, "gov.cn": true, "edu.cn": true,
	"ac.cn": true, "com.hk": true, "org.hk": true, "com.tw": true, "org.tw": true,
	"co.jp": true, "co.uk": true, "com.au": true, "com.sg": true,
}

// NormalizeRootDomain 把名单里常见的写法（完整 URL、带端口、大小写、结尾点）
// 归一成根域名。它只做"能确定的那部分"：没有公共后缀表，所以取根域用的是
// 最后两段 + 少量两段式后缀的规则。
func NormalizeRootDomain(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("domain is empty")
	}
	if index := strings.Index(trimmed, "://"); index >= 0 {
		trimmed = trimmed[index+3:]
	}
	if index := strings.IndexAny(trimmed, "/?#"); index >= 0 {
		trimmed = trimmed[:index]
	}
	if index := strings.LastIndex(trimmed, "@"); index >= 0 {
		trimmed = trimmed[index+1:]
	}
	trimmed = strings.ToLower(strings.TrimSpace(trimmed))
	trimmed = strings.TrimSuffix(trimmed, ".")
	if host, _, found := strings.Cut(trimmed, ":"); found {
		trimmed = host
	}
	trimmed = strings.TrimPrefix(trimmed, "www.")
	if trimmed == "" {
		return "", errors.New("domain is empty after normalization")
	}
	labels := strings.Split(trimmed, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("domain %q has no dot, so it is not a domain (a brand name is not a domain)", raw)
	}
	for _, label := range labels {
		if !isValidDNSLabel(label) {
			return "", fmt.Errorf("domain %q has an invalid label %q", raw, label)
		}
	}
	if len(labels[len(labels)-1]) < 2 {
		return "", fmt.Errorf("domain %q has no plausible top-level label", raw)
	}
	if len(labels) >= 3 && twoPartSuffixes[strings.Join(labels[len(labels)-2:], ".")] {
		return strings.Join(labels[len(labels)-3:], "."), nil
	}
	return strings.Join(labels[len(labels)-2:], "."), nil
}

func isValidDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// ParseSubjectList 解析外部主体名单。JSON 与 CSV 两种形态都支持，字段名有一组
// 别名（中英文都收），因为名单是人写出来的，不能要求对方先按我们的键名改一遍。
func ParseSubjectList(data []byte, format string) ([]SubjectInput, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return parseSubjectListJSON(data)
	case "csv":
		return parseSubjectListCSV(data)
	case "":
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil, errors.New("subject list is empty")
		}
		if trimmed[0] == '[' || trimmed[0] == '{' {
			return parseSubjectListJSON(data)
		}
		return parseSubjectListCSV(data)
	default:
		return nil, fmt.Errorf("unknown subject list format %q: use json, csv or empty to auto-detect", format)
	}
}

func parseSubjectListJSON(data []byte) ([]SubjectInput, error) {
	var rows []map[string]interface{}
	if err := json.Unmarshal(data, &rows); err != nil {
		// 单个对象也接受：调用方只导出一条时不该为此再包一层数组。
		var single map[string]interface{}
		if singleErr := json.Unmarshal(data, &single); singleErr != nil {
			return nil, fmt.Errorf("subject list is not a JSON array of objects: %w", err)
		}
		rows = []map[string]interface{}{single}
	}
	inputs := make([]SubjectInput, 0, len(rows))
	for index, row := range rows {
		expanded, err := expandRow(row, index)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, expanded...)
	}
	if len(inputs) == 0 {
		return nil, errors.New("subject list has no usable row: every row needs a complete unit name or a root domain")
	}
	return inputs, nil
}

func parseSubjectListCSV(data []byte) ([]SubjectInput, error) {
	reader := csv.NewReader(strings.NewReader(string(data)))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("subject list is empty")
		}
		return nil, fmt.Errorf("read subject list header: %w", err)
	}
	columns := make([]string, len(header))
	for i, name := range header {
		columns[i] = canonicalField(name)
	}
	inputs := make([]SubjectInput, 0, 8)
	for index := 0; ; index++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read subject list row %d: %w", index+2, err)
		}
		values := make(map[string]interface{}, len(row))
		for i, value := range row {
			if i >= len(columns) || columns[i] == "" {
				continue
			}
			values[columns[i]] = value
		}
		expanded, err := expandRow(values, index)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, expanded...)
	}
	if len(inputs) == 0 {
		return nil, errors.New("subject list has no usable row: every row needs a complete unit name or a root domain")
	}
	return inputs, nil
}

// expandRow 把一行（JSON 对象或 CSV 行）变成一条或多条种子。域名列是数组时按
// 每个域名各出一条，其它字段照抄——一份名单里"一家公司多个域名"是常态。
func expandRow(row map[string]interface{}, index int) ([]SubjectInput, error) {
	values := make(map[string]interface{}, len(row))
	for key, value := range row {
		values[canonicalField(key)] = value
	}
	base := SubjectInput{
		UnitName:   stringValue(values["unit_name"]),
		Licence:    stringValue(values["licence"]),
		Relation:   stringValue(values["relation"]),
		Stake:      stringValue(values["stake"]),
		Source:     stringValue(values["source"]),
		SourceRef:  stringValue(values["source_ref"]),
		ProvidedAt: timePointer(values["provided_at"]),
	}
	if base.Source == "" {
		base.Source = SourceExternalList
	}
	domains := stringValues(values["root_domain"])
	if base.UnitName == "" && len(domains) == 0 {
		return nil, fmt.Errorf("subject list row %d has neither a unit name nor a root domain", index+1)
	}
	if len(domains) == 0 {
		return []SubjectInput{base}, nil
	}
	expanded := make([]SubjectInput, 0, len(domains))
	for _, domain := range domains {
		item := base
		item.RootDomain = strings.TrimSpace(domain)
		expanded = append(expanded, item)
	}
	return expanded, nil
}

// canonicalField 把名单里的列名归一到内部键名：大小写、空格、连字符和下划线都
// 不影响识别，中英文别名都收。
func canonicalField(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	// 下划线、空格、连字符与 BOM 都不参与识别：unit_name / unit name / unit-name
	// 是同一个列。
	name = strings.NewReplacer(" ", "", "_", "", "-", "", "\ufeff", "").Replace(name)
	switch name {
	case "unit_name", "unitname", "company", "companyname", "entity", "entityname", "name", "单位名", "单位名称", "公司名", "公司名称", "企业名", "企业名称", "主体", "主体名称":
		return "unit_name"
	case "rootdomain", "rootdomains", "domain", "domains", "域名", "根域名", "主域名":
		return "root_domain"
	case "licence", "license", "icp", "icp_number", "icpnumber", "备案号", "备案编号":
		return "licence"
	case "relation", "relations", "关系", "关联关系":
		return "relation"
	case "stake", "share", "shareholding", "ratio", "持股比例", "占比", "出资比例":
		return "stake"
	case "source", "来源":
		return "source"
	case "source_ref", "sourceref", "ref", "url", "来源地址", "来源链接":
		return "source_ref"
	case "provided_at", "providedat", "time", "date", "时间":
		return "provided_at"
	default:
		return name
	}
}

func stringValue(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strings.TrimSpace(fmt.Sprintf("%v", typed))
	case bool:
		return fmt.Sprintf("%t", typed)
	case nil:
		return ""
	default:
		return ""
	}
}

func stringValues(value interface{}) []string {
	switch typed := value.(type) {
	case []interface{}:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := stringValue(item); text != "" {
				values = append(values, text)
			}
		}
		return values
	default:
		if text := stringValue(value); text != "" {
			// 分号或换行分隔的多值写法在人工名单里很常见。
			if strings.ContainsAny(text, ";；\n") {
				parts := strings.FieldsFunc(text, func(r rune) bool { return r == ';' || r == '；' || r == '\n' })
				values := make([]string, 0, len(parts))
				for _, part := range parts {
					if part = strings.TrimSpace(part); part != "" {
						values = append(values, part)
					}
				}
				return values
			}
			return []string{text}
		}
		return nil
	}
}

func timeValue(value interface{}) time.Time {
	text := stringValue(value)
	if text == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

// timePointer 是 timeValue 的指针版：零值以 nil 表达，JSON 里整个键消失，
// 而不是留一个 "0001-01-01T00:00:00Z"。
func timePointer(value interface{}) *time.Time {
	if parsed := timeValue(value); !parsed.IsZero() {
		return &parsed
	}
	return nil
}
