package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// DayDayMap 是纯 API 通道：登录态与浏览器不参与（见施工单 W3）。
const (
	dayDayMapSearchPath = "/api/v1/raymap/search/all"
	// DayDayMapDefaultBaseURL 是官方根地址。
	DayDayMapDefaultBaseURL = "https://www.daydaymap.com"
	// dayDayMapSuccessCode 是响应体里的成功码（HTTP 200 之外还有自己的一套码）。
	dayDayMapSuccessCode = 200
	// dayDayMapMaxPageSize 是官方文档给的 page_size 上限。
	dayDayMapMaxPageSize = 10000
	// dayDayMapTotalCap 是官方错误码 2005 说的总量上限：再多也只能看到前 1 万条。
	dayDayMapTotalCap = 10000
)

// DayDayMapAdapter 是 DayDayMap 引擎适配器。
type DayDayMapAdapter struct {
	baseAdapter
}

// NewDayDayMapAdapter 用一把 API Key 建适配器。
func NewDayDayMapAdapter(apiKey string) *DayDayMapAdapter {
	return NewDayDayMapAdapterWithBaseURL(apiKey, "")
}

// NewDayDayMapAdapterWithBaseURL 与 NewDayDayMapAdapter 相同，但允许覆盖根地址
// （自建代理或测试用）。留空时用官方地址。
func NewDayDayMapAdapterWithBaseURL(apiKey, baseURL string) *DayDayMapAdapter {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DayDayMapDefaultBaseURL
	}
	trimmed := strings.TrimSpace(apiKey)
	return &DayDayMapAdapter{
		baseAdapter: baseAdapter{
			meta: EngineMeta{
				Name:       "daydaymap",
				Type:       EngineTypeAPI,
				AuthMethod: AuthMethodAPIKey,
				RateLimit: RateLimitConfig{
					// 官方默认 QPS 3：这是上游自己给的节奏，不是本地推算。
					QPS:               3,
					RequestsPerMinute: 180,
				},
				CostModel: CostModel{CostPerQuery: 1.0},
				Enabled:   true,
			},
			apiKey:  trimmed,
			baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
			client:  resty.New().SetTimeout(30 * time.Second),
			authed:  trimmed != "",
		},
	}
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《DayDayMap查询语法及API文档》写成，并用 2026-09-19 的真实响应做过复核；
// 官方语法与字段会变，改这里之前先复核该文档。
func (d *DayDayMapAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name:           "DayDayMap",
		PrecisionTiers: precisionTiers("daydaymap"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `= (模糊匹配)  == (精确匹配)  != (排除)  && (AND)  || (OR)  () (分组)  > >= < <= (仅端口、时间等官方支持比较的字段)`,
			FieldFormat:     `field="value"，字段带命名空间前缀：ip.*、web.*、protocol.*、cert.*、icp.*、asn.*、app.*`,
			Quoting:         `搜索字符串一律用双引号包住，且不区分大小写：ip.country="中国"；数值字段同样加引号：ip.port="443"`,
			ExampleSimple:   `web.title="后台登录"`,
			ExampleCombined: `ip.country="中国" && web.server="Nginx"`,
			ExampleComplex:  `(web.server="Apache" || web.server="Nginx") && ip.tag!="CDN" && ip.port>="80" && ip.port<="1024"`,
			Notes: `连接符是符号：&& 与 || 和 !=，不是 AND / OR / NOT 英文词。= 是模糊匹配、== 是精确匹配、!= 是排除；` +
				`只有官方明确支持的字段（端口、时间、证书时间）能用 > >= < <=。字段有命名空间前缀，也有别名写法` +
				`（ip.port 可写 port、web.server 可写 server、web.title 可写 title）。` +
				`实测提醒：ip="8.8.8.8" 用 = 时命中的不止那一个 IP（返回 total 一万多条），要精确匹配单个 IP 用 ==。` +
				`API 侧提交前关键词要 base64，page 合法范围 1~10000，且总量最多前 1 万条（错误码 2005）。`,
			Provenance: syntaxProvenanceDayDayMap,
		},
		SupportedFields: []string{"ip", "ip.port", "ip.country", "ip.province", "ip.city", "ip.isp", "ip.os", "ip.os_family", "ip.tag", "ip.industry", "is_ipv6", "domain", "web.title", "web.server", "web.status_code", "web.header", "web.body", "web.lang", "web.icon", "protocol.transport", "protocol.service", "protocol.banner", "cert", "cert.is_expired", "icp.number", "icp.name", "asn.number", "app.name", "device", "time"},
		Strengths:       []string{"中文地理与行业标签", "ICP 备案字段", "组件与设备指纹", "证书字段（含过期判断）"},
		RateLimit:       d.meta.RateLimit,
		CostModel:       d.meta.CostModel,
	}
}

func (d *DayDayMapAdapter) Authenticate(ctx context.Context) error {
	// 不主动打上游：凭据可用性由第一次真实查询证明，这里只检查有没有配置。
	if d.apiKey == "" {
		return ErrAuthenticationFailed
	}
	d.authed = true
	return nil
}

// Search 执行一次关键词查询。关键词按上游要求先做 base64。
func (d *DayDayMapAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !d.IsAuthenticated() {
		return nil, ErrAuthenticationFailed
	}
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("daydaymap: query is required")
	}

	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, dayDayMapMaxPageSize)
	payload := dayDayMapSearchRequest{
		Page:     page,
		PageSize: pageSize,
		Keyword:  base64.StdEncoding.EncodeToString([]byte(query)),
	}

	response, err := d.client.R().
		SetContext(ctx).
		SetHeader("api-key", d.apiKey).
		SetHeader("Content-Type", "application/json").
		SetBody(payload).
		Post(d.baseURL + dayDayMapSearchPath)
	if err != nil {
		return nil, SearchFailure("daydaymap", 0, "", RedactedRequestError("daydaymap api request failed", err))
	}
	if response.StatusCode() != http.StatusOK {
		return nil, SearchFailure("daydaymap", response.StatusCode(), SanitizeBody(response.String()), nil)
	}

	var decoded dayDayMapSearchResponse
	if err := json.Unmarshal(response.Body(), &decoded); err != nil {
		return nil, SearchFailure("daydaymap", 0, "decode daydaymap search response failed: "+err.Error(), err)
	}
	if decoded.Code != dayDayMapSuccessCode {
		return nil, dayDayMapBusinessFailure(decoded.Code, decoded.Msg)
	}

	assets := make([]*model.Asset, 0, len(decoded.Data.List))
	for index := range decoded.Data.List {
		if asset := dayDayMapAsset(&decoded.Data.List[index]); asset != nil {
			assets = append(assets, asset)
		}
	}
	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:     page,
			PageSize: pageSize,
			// total 缺失时是"未知"，不是"没有匹配"：两者对使用者的含义不同。
			UpstreamTotal:      decoded.Data.Total.Int(),
			UpstreamTotalKnown: decoded.Data.Total != nil,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"daydaymap"},
			Channel:       "api",
			ExecutionTime: response.Time(),
		},
	}
	result.FinishPagination()
	return result, nil
}

// GetQuota 报告额度。DayDayMap 没有独立的配额端点，积分与余额只能在上游控制台
// 查看，所以这里如实说"上游不提供"，不编一个数字。
func (d *DayDayMapAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	return &QuotaStatus{
		Engine:        "daydaymap",
		HasAPIKey:     d.IsAuthenticated(),
		BalanceKnown:  false,
		Error:         "DayDayMap 没有配额查询接口：积分与会员权益只能在上游控制台查看",
		LastCheckTime: time.Now(),
	}, nil
}

// dayDayMapFailureKind 把上游业务码翻成"这把凭据还行不行"的结论。六个码里只有
// 2001（api-key 错误）与 2004（积分不足）说明换一把 Key 可能有用；2003 是会员
// 权限，换同档位的 Key 一样不行；2002/2005/2006 跟凭据无关。
func dayDayMapFailureKind(code int) CredentialFailureKind {
	switch code {
	case 2001:
		return FailureInvalidCredential
	case 2003:
		return FailureForbidden
	case 2004:
		return FailureQuotaExhausted
	default:
		return FailureUpstream
	}
}

func dayDayMapBusinessFailure(code int, message string) *CredentialError {
	detail := strings.TrimSpace(message)
	if detail == "" {
		detail = "上游没有给出说明"
	}
	if code == 2005 {
		detail += fmt.Sprintf("（上游最多只允许查看前 %d 条）", dayDayMapTotalCap)
	}
	return SearchFailureWithKind("daydaymap", dayDayMapFailureKind(code),
		statusFromCode(code), fmt.Sprintf("daydaymap api code %d: %s", code, detail), nil)
}

// dayDayMapSearchRequest 是 POST 报文。keyword 是查询语句的 base64，不是原文。
type dayDayMapSearchRequest struct {
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	Keyword  string `json:"keyword"`
}

// dayDayMapSearchResponse 是响应外壳：HTTP 200 之外还有自己的一套 code。
type dayDayMapSearchResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		List     []dayDayMapItem `json:"list"`
		Total    *dayDayMapInt   `json:"total"`
		Page     *dayDayMapInt   `json:"page"`
		PageSize *dayDayMapInt   `json:"page_size"`
	} `json:"data"`
}

// dayDayMapInt 是可选的数值：区分"上游给了 0"与"上游没给这个字段"。
type dayDayMapInt int

func (n *dayDayMapInt) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" {
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		text = strings.TrimSpace(value)
		if text == "" {
			return nil
		}
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return fmt.Errorf("daydaymap: %q is not a number", text)
	}
	*n = dayDayMapInt(number)
	return nil
}

// Int 返回数值；未设置时返回 0。
func (n *dayDayMapInt) Int() int {
	if n == nil {
		return 0
	}
	return int(*n)
}

// dayDayMapNumber 接受数字或字符串，并保留解析不了的原文。上游会对敏感字段做
// 掩码脱敏（端口可能是 "4****"），解析不出整数时按未知处理，但原文不能丢。
type dayDayMapNumber struct {
	Value int
	Raw   string
}

func (n *dayDayMapNumber) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" {
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return nil
		}
		if number, err := strconv.Atoi(trimmed); err == nil {
			n.Value = number
			return nil
		}
		n.Raw = trimmed
		return nil
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return fmt.Errorf("daydaymap: %q is not a port number", text)
	}
	n.Value = int(number)
	return nil
}

// dayDayMapItem 是 list 里的一条资产。本地只声明用得上的字段，没声明的键留在
// Unknown 里进资产 extra：上游加字段时不能静默丢掉。
type dayDayMapItem struct {
	IP             string                     `json:"ip"`
	Port           dayDayMapNumber            `json:"port"`
	Protocol       string                     `json:"protocol"`
	Service        string                     `json:"service"`
	Domain         string                     `json:"domain"`
	URL            string                     `json:"url"`
	Title          string                     `json:"title"`
	Server         string                     `json:"server"`
	Header         string                     `json:"header"`
	Banner         string                     `json:"banner"`
	Body           string                     `json:"body"`
	WebBody        string                     `json:"web_body"`
	Web            *dayDayMapWeb              `json:"web"`
	Cert           string                     `json:"cert"`
	CertSelfSigned *bool                      `json:"cert_selfsigned"`
	IconMD5        string                     `json:"icon_md5"`
	OS             string                     `json:"os"`
	Lang           string                     `json:"lang"`
	Device         string                     `json:"device"`
	DeviceType     string                     `json:"device_type"`
	Manufacturer   string                     `json:"manufacturer"`
	Product        []string                   `json:"product"`
	Tags           []string                   `json:"tags"`
	Industry       []string                   `json:"industry"`
	ICPRegName     string                     `json:"icp_reg_name"`
	ASN            string                     `json:"asn"`
	ASNOrg         string                     `json:"asn_org"`
	ISP            string                     `json:"isp"`
	Country        string                     `json:"country"`
	CountryCode    string                     `json:"country_code"`
	Province       string                     `json:"province"`
	City           string                     `json:"city"`
	Continent      string                     `json:"continent"`
	PostalCode     string                     `json:"postal_code"`
	Latitude       *float64                   `json:"latitude"`
	Longitude      *float64                   `json:"longitude"`
	TimeStamp      string                     `json:"time_stamp"`
	IsIPv6         *bool                      `json:"is_ipv6"`
	IsWebsite      *bool                      `json:"is_website"`
	SSL            json.RawMessage            `json:"ssl"`
	Unknown        map[string]json.RawMessage `json:"-"`
}

type dayDayMapWeb struct {
	Body string `json:"body"`
}

// dayDayMapDeclaredItemFields 是 dayDayMapItem 已声明的键，用来挑出"没声明的字段"。
var dayDayMapDeclaredItemFields = []string{
	"ip", "port", "protocol", "service", "domain", "url", "title", "server", "header",
	"banner", "body", "web_body", "web", "cert", "cert_selfsigned", "icon_md5", "os", "lang", "device", "device_type",
	"manufacturer", "product", "tags", "industry", "icp_reg_name", "asn", "asn_org", "isp",
	"country", "country_code", "province", "city", "continent", "postal_code", "latitude",
	"longitude", "time_stamp", "is_ipv6", "is_website", "ssl",
}

func (i *dayDayMapItem) UnmarshalJSON(data []byte) error {
	type declared dayDayMapItem
	var fields declared
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for _, key := range dayDayMapDeclaredItemFields {
		delete(all, key)
	}
	*i = dayDayMapItem(fields)
	if len(all) > 0 {
		i.Unknown = all
	}
	return nil
}

// dayDayMapAsset 把一条上游记录转成资产。没有 IP 的记录直接丢掉：那不是资产。
func dayDayMapAsset(item *dayDayMapItem) *model.Asset {
	ip := strings.TrimSpace(item.IP)
	if ip == "" {
		return nil
	}
	extra := dayDayMapExtra(item)
	if body, truncated := truncateAssetBody(dayDayMapBody(item)); body != "" {
		extra["body"] = body
		if truncated {
			extra[ExtraBodyTruncatedKey] = true
		}
	}
	banner, bannerTruncated := truncateAssetBanner(item.Banner)
	if banner != "" && bannerTruncated {
		extra[ExtraBannerTruncatedKey] = true
	}
	return &model.Asset{
		ID:       fmt.Sprintf("daydaymap_%s_%d", ip, item.Port.Value),
		IP:       ip,
		Port:     item.Port.Value,
		Protocol: firstNonEmpty(item.Service, item.Protocol),
		Host:     strings.TrimSpace(item.Domain),
		URL:      item.URL,
		Title:    item.Title,
		Server:   item.Server,
		Header:   item.Header,
		Banner:   banner,
		Source:   "daydaymap",
		Sources:  []string{"daydaymap"},
		Extra:    extra,
	}
}

// dayDayMapBody 按上游的三种形状取正文。顶层 body 是正式字段，web_body 是
// 网页专用字段，嵌套 web.body 是兼容形状；不合并三份，避免同一页内容重复。
func dayDayMapBody(item *dayDayMapItem) string {
	if strings.TrimSpace(item.Body) != "" {
		return item.Body
	}
	if strings.TrimSpace(item.WebBody) != "" {
		return item.WebBody
	}
	if item.Web != nil {
		return item.Web.Body
	}
	return ""
}

// dayDayMapExtra 把上游的其余字段并入资产。标量与短列表照原样带上；ssl 整块是
// 上游自己的结构，原样保留（本地不声明它的字段名，免得上游一改就解析失败）。
func dayDayMapExtra(item *dayDayMapItem) map[string]interface{} {
	extra := map[string]interface{}{}
	for key, value := range map[string]string{
		"transport_protocol": item.Protocol,
		"service":            item.Service,
		"domain":             item.Domain,
		"country":            item.Country,
		"country_code":       item.CountryCode,
		"province":           item.Province,
		"city":               item.City,
		"continent":          item.Continent,
		"postal_code":        item.PostalCode,
		"isp":                item.ISP,
		"asn":                item.ASN,
		"asn_org":            item.ASNOrg,
		"os":                 item.OS,
		"lang":               item.Lang,
		"device":             item.Device,
		"device_type":        item.DeviceType,
		"manufacturer":       item.Manufacturer,
		"cert":               item.Cert,
		"icp_reg_name":       item.ICPRegName,
		"icon_md5":           item.IconMD5,
		"time_stamp":         item.TimeStamp,
	} {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			extra[key] = trimmed
		}
	}
	if item.Port.Raw != "" {
		// 上游把端口掩码脱敏（如 "4****"）时，数字解析不出来，原文必须留着。
		extra["port_raw"] = item.Port.Raw
	}
	if len(item.Product) > 0 {
		extra["product"] = item.Product
	}
	if len(item.Tags) > 0 {
		extra["tags"] = item.Tags
	}
	if len(item.Industry) > 0 {
		extra["industry"] = item.Industry
	}
	if item.CertSelfSigned != nil {
		extra["cert_selfsigned"] = *item.CertSelfSigned
	}
	if item.Latitude != nil {
		extra["latitude"] = *item.Latitude
	}
	if item.Longitude != nil {
		extra["longitude"] = *item.Longitude
	}
	if item.IsIPv6 != nil {
		extra["is_ipv6"] = *item.IsIPv6
	}
	if item.IsWebsite != nil {
		extra["is_website"] = *item.IsWebsite
	}
	if len(item.SSL) > 0 && string(item.SSL) != "null" {
		extra["ssl"] = item.SSL
	}
	if len(item.Unknown) > 0 {
		extra["unknown"] = item.Unknown
		// 未声明的键同时扁平并进来。只塞进 unknown 的话，下游
		// correlationFingerprints 从 Extra 顶层按键名找 cert / icon，
		// 埋在两层下面的值它够不着——上游新加一个指纹字段照样等于没发。
		// 嵌套那份保留作原始留痕，扁平不等于替换。
		mergeFlatUnknown(extra, item.Unknown)
	}
	return extra
}
