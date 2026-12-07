package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// HunterAdapter is the Hunter engine adapter for v2.0
type HunterAdapter struct {
	baseAdapter
}

// NewHunterAdapter creates a new Hunter adapter
// NewHunterAdapter 用内置的官方地址建适配器。要走配置里
// engines.hunter.base_url 的调用方应该用 NewHunterAdapterWithBaseURL——
// config/defaults.go 给这个键设了默认值、config/validation.go 还要求它非空，
// 适配器却不读它，等于配置层三件套齐全而旋钮是假的。
func NewHunterAdapter(apiKey string) *HunterAdapter {
	return NewHunterAdapterWithBaseURL(apiKey, "")
}

// NewHunterAdapterWithBaseURL 建 Hunter 适配器，baseURL 留空时用官方地址。
// 镜像或代理部署要把请求指到别处，只能靠这一条路。
func NewHunterAdapterWithBaseURL(apiKey, baseURL string) *HunterAdapter {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://hunter.qianxin.com/openApi"
	}
	return &HunterAdapter{
		baseAdapter: baseAdapter{
			meta: EngineMeta{
				Name:       "hunter",
				Type:       EngineTypeBoth,
				AuthMethod: AuthMethodAPIKey,
				RateLimit: RateLimitConfig{
					QPS:               5,
					RequestsPerMinute: 60,
					RequestsPerDay:    20000,
				},
				CostModel: CostModel{
					CostPerQuery: 0.5,
					CostPerAsset: 0.05,
					FreeQuota:    500,
				},
				Enabled: true,
			},
			apiKey:  apiKey,
			baseURL: baseURL,
			client:  resty.New().SetTimeout(30 * time.Second),
			authed:  apiKey != "",
		},
	}
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《Hunter查询语法及API文档》写成；官方平台语法会变，改这里之前先复核该文档。
func (h *HunterAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name:           "Hunter",
		PrecisionTiers: precisionTiers("hunter"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `= (模糊匹配)  == (精确)  != (排除)  && (AND)  || (OR)  () (分组)  > < (仅数值字段，如 ip.port_count>"2")`,
			FieldFormat:     `field="value"`,
			Quoting:         `字符串一律加双引号；ip.port 这类数值字段可以不加引号：ip.port=443`,
			ExampleSimple:   `web.title="后台登录"`,
			ExampleCombined: `domain.suffix="example.com" && web.status_code="200"`,
			ExampleComplex:  `(ip.country="日本" || ip.country="新加坡") && ip.port="443" && web.title="登录"`,
			Notes:           `连接符是符号 && / || / !=，不是 AND / OR 英文词。字段带命名空间前缀：ip.*（ip.port、ip.country、ip.province、ip.city、ip.asn、ip.org、ip.isp）、domain.*（domain.suffix 覆盖子域）、web.*（web.title、web.body、web.header、web.status_code）、protocol.*（protocol.banner）。ICP 与企业关联字段需要账号权益；少见字段以登录后搜索框的语法提示为准。`,
			Provenance:      syntaxProvenanceHunter,
		},
		SupportedFields: []string{"ip", "ip.port", "ip.port_count", "ip.country", "ip.province", "ip.city", "ip.asn", "ip.org", "ip.isp", "domain", "domain.suffix", "web.title", "web.body", "web.header", "web.status_code", "protocol", "protocol.banner", "header.server", "app.name", "cert", "icp"},
		Strengths:       []string{"ICP备案查询", "企业信息关联", "组件指纹识别"},
		RateLimit:       h.meta.RateLimit,
		CostModel:       h.meta.CostModel,
	}
}

func (h *HunterAdapter) Authenticate(ctx context.Context) error {
	// 只有 API Key 一种凭据来源：Cookie/浏览器登录态通道不在这台引擎上提供。
	if h.apiKey == "" {
		return ErrAuthenticationFailed
	}
	h.authed = true
	return nil
}

func (h *HunterAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !h.authed {
		return nil, ErrAuthenticationFailed
	}

	return h.searchWithAPIKey(ctx, query, opts)
}

// searchWithAPIKey 使用 API Key 查询
func (h *HunterAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	// page_size 是上游页宽，只能来自 PageSize；MaxAssets 是调用方的总量
	// 预算，只约束一页抓多少，不替换 PageSize。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	httpReq := h.client.R().
		SetContext(ctx).
		SetQueryParam("search", queryBase64).
		SetQueryParam("api-key", h.apiKey).
		SetQueryParam("page", fmt.Sprintf("%d", page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", pageSize)).
		SetQueryParam("is_web", "3")

	httpResp, err := httpReq.Get(h.baseURL + "/search")
	if err != nil {
		return nil, SearchFailure("hunter", 0, "", RedactedRequestError("hunter api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	var envelope struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(httpResp.Body(), &envelope); err != nil {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), "hunter returned non-JSON response: "+SanitizeBody(httpResp.String()), err)
	}

	if envelope.Code != 200 {
		return nil, SearchFailure("hunter", statusFromCode(envelope.Code), envelope.Message, nil)
	}

	var data struct {
		Total        int             `json:"total"`
		Arr          []hunterRecord  `json:"arr"`
		ConsumeQuota json.RawMessage `json:"consume_quota"`
		RestQuota    json.RawMessage `json:"rest_quota"`
		SyntaxPrompt string          `json:"syntax_prompt"`
	}
	trimmedData := bytes.TrimSpace(envelope.Data)
	if len(trimmedData) > 0 && !bytes.Equal(trimmedData, []byte("null")) {
		if err := json.Unmarshal(trimmedData, &data); err != nil {
			return nil, SearchFailure("hunter", httpResp.StatusCode(), "decode hunter search data failed: "+err.Error(), err)
		}
	}

	assets := h.parseResults(data.Arr)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      data.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"hunter"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
		// Hunter 在搜索响应里直接回了自己口径的消耗计数，照原样记录；没有
		// 解析出任何计数时留作显式未知，不从配置单价推算。
		Cost: hunterCost(data.ConsumeQuota, data.RestQuota),
	}
	result.FinishPagination()
	return result, nil
}

// hunterRecord 是 Hunter 搜索响应里的一条资产。字段名逐条对照 v1 适配器
// （internal/adapter/hunter.go:36-56）与 v1 抓包解析器
// （internal/screenshot/network_collector.go:339）确定，**不是**照誊写的文档：
// 2026-10-13 对照 v1 时发现这里原来把标题读成 `title`，而 Hunter 实际发的是
// `web_title`——于是每条 Hunter 资产的标题都是空的，而且不报错。
// `header_server` / `status_code` / `isp` / `as_org` 四个字段原来根本没读，
// 而 v2 的 model.Asset 有 Server 与 StatusCode 两个位子空着。
//
// Port 用 json.RawMessage：v1 那边是 float64 并注释"float64 in JSON"，
// 但同一个字段在不同部署上既有数字也有字符串，写死 int 会让整条响应解析失败。
// hunterComponent 容忍上游把 component 返回成字符串、字符串数组、对象数组
// （如 `[{"name":"nginx","version":"1.18.0"}]`）或 null。
// 实测：Hunter 对不同查询会返回数组形态，原实现声明为 string 会导致整页
// JSON 解码失败并把整个引擎判为 upstream_error。这里统一归一成列表，渲染时用逗号拼回。
type hunterComponent []string

func (c *hunterComponent) UnmarshalJSON(b []byte) error {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*c = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			*c = nil
			return nil
		}
		*c = hunterComponent{s}
		return nil
	}
	var arr []string
	if err := json.Unmarshal(trimmed, &arr); err == nil {
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if item = strings.TrimSpace(item); item != "" {
				out = append(out, item)
			}
		}
		*c = hunterComponent(out)
		return nil
	}
	var objs []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(trimmed, &objs); err == nil {
		out := make([]string, 0, len(objs))
		for _, obj := range objs {
			name := strings.TrimSpace(obj.Name)
			version := strings.TrimSpace(obj.Version)
			if name == "" {
				continue
			}
			if version != "" {
				out = append(out, name+"/"+version)
			} else {
				out = append(out, name)
			}
		}
		*c = hunterComponent(out)
		return nil
	}
	*c = nil // 其它形态当作空，不让单个字段拖垮整页
	return nil
}

func (c hunterComponent) String() string { return strings.Join(c, ",") }

type hunterRecord struct {
	URL            string          `json:"url"`
	IP             string          `json:"ip"`
	Port           json.RawMessage `json:"port"`
	Protocol       string          `json:"protocol"`
	WebTitle       string          `json:"web_title"`
	HeaderServer   string          `json:"header_server"`
	StatusCode     json.RawMessage `json:"status_code"`
	Company        string          `json:"company"`
	Component      hunterComponent `json:"component"`
	IcpName        string          `json:"icp_name"`
	IcpNumber      string          `json:"icp_number"`
	Banner         string          `json:"banner"`
	WebBody        string          `json:"web_body"`
	Body           string          `json:"body"`
	Web            *hunterWeb      `json:"web"`
	Domain         string          `json:"domain"`
	Number         string          `json:"number"`
	Country        string          `json:"country"`
	Province       string          `json:"province"`
	City           string          `json:"city"`
	ISP            string          `json:"isp"`
	AsOrg          string          `json:"as_org"`
	UpdatedAt      string          `json:"updated_at"`
	IsRisk         string          `json:"is_risk"`
	IsRiskProtocol string          `json:"is_risk_protocol"`
	// Extra 收上游发来但上面没声明的键。Hunter 的能力表把 cert 列为可查字段，
	// 响应里也有它，但结构体不声明就整列被 encoding/json 静默丢掉——而
	// correlationFingerprints 正是从 Extra 里按 cert / icon 键名取指纹的。
	Extra map[string]interface{} `json:"-"`
}

type hunterWeb struct {
	Body string `json:"body"`
}

// UnmarshalJSON 把 hunterRecord 没声明的键收进 Extra，形状照 Quake 那一份：
// 类型别名绕过自身的 UnmarshalJSON，rawUnknown 按已知键名挑出其余键。
func (r *hunterRecord) UnmarshalJSON(data []byte) error {
	type alias hunterRecord
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*r = hunterRecord(aux)
	r.Extra = extra
	return nil
}

// parseResults 解析结果
func (h *HunterAdapter) parseResults(arr []hunterRecord) []*model.Asset {
	assets := make([]*model.Asset, 0, len(arr))
	for _, r := range arr {
		extra := hunterExtra(r)
		if body, truncated := truncateAssetBody(hunterBody(r)); body != "" {
			extra["body"] = body
			if truncated {
				extra[ExtraBodyTruncatedKey] = true
			}
		}
		banner, bannerTruncated := truncateAssetBanner(r.Banner)
		if banner != "" && bannerTruncated {
			extra[ExtraBannerTruncatedKey] = true
		}
		asset := &model.Asset{
			ID:         fmt.Sprintf("hunter_%s_%d", r.IP, hunterPort(r.Port)),
			IP:         r.IP,
			Port:       hunterPort(r.Port),
			Protocol:   r.Protocol,
			Host:       r.Domain,
			URL:        r.URL,
			Title:      r.WebTitle,
			Server:     r.HeaderServer,
			StatusCode: hunterInt(r.StatusCode),
			Banner:     banner,
			Source:     "hunter",
			Sources:    []string{"hunter"},
			Extra:      extra,
		}
		assets = append(assets, asset)
	}
	return assets
}

// hunterBody 按字段可靠度取正文：顶层 web_body 是 Hunter 已解析的网页正文，
// body 是通用响应正文，嵌套 web.body 则是另一种部署形状。先到先取，不做拼接：
// 拼接会把重复的整页内容放大一倍，也会让"来源是哪一个字段"变得不可追溯。
func hunterBody(r hunterRecord) string {
	if strings.TrimSpace(r.WebBody) != "" {
		return r.WebBody
	}
	if strings.TrimSpace(r.Body) != "" {
		return r.Body
	}
	if r.Web != nil {
		return r.Web.Body
	}
	return ""
}

// hunterExtra 先写已知字段，再把上游没声明的键并进来。顺序不能反：同键时
// 已知字段赢，否则上游某个叫 country 的新形状会盖掉已经解析好的那一列。
func hunterExtra(r hunterRecord) map[string]interface{} {
	extra := map[string]interface{}{
		"country":    r.Country,
		"province":   r.Province,
		"city":       r.City,
		"domain":     r.Domain,
		"company":    r.Company,
		"component":  r.Component.String(),
		"updated_at": r.UpdatedAt,
		// isp / as_org 在 v1 里是一等字段，v2 的 model.Asset 没有对应
		// 的位子，只能进 Extra。写进去而不是丢掉：下游自己会来取。
		"isp":    r.ISP,
		"as_org": r.AsOrg,
	}
	mergeExtraMissing(extra, r.Extra)
	return extra
}

// hunterPort / hunterInt 接受数字或十进制字符串。Hunter 的 port 与 status_code
// 在不同部署上两种形状都出现过（v1 用 float64 并特意注释过），写死一种类型
// 会让另一种形状的整条响应解析失败——那是一次"搜索失败"，不是"没有资产"。
func hunterPort(raw json.RawMessage) int {
	if value, ok := parseUpstreamNumber(raw); ok {
		return int(value)
	}
	return 0
}

func hunterInt(raw json.RawMessage) int {
	if value, ok := parseUpstreamNumber(raw); ok {
		return int(value)
	}
	return 0
}

// hunterCost records the consumption counters Hunter itself put in the search
// response. Only the counters that actually parsed are reported; when the
// response carried none, the result is the explicit unknown rather than an
// empty-but-known value.
func hunterCost(consume, rest json.RawMessage) SearchCost {
	report := map[string]float64{}
	if value, ok := parseUpstreamNumber(consume); ok {
		report["consume_quota"] = value
	}
	if value, ok := parseUpstreamNumber(rest); ok {
		report["rest_quota"] = value
	}
	if len(report) == 0 {
		return SearchCost{}
	}
	return SearchCost{Known: true, UpstreamReport: report, Source: "hunter search response"}
}

func (h *HunterAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !h.authed {
		return &QuotaStatus{
			Engine:    "hunter",
			HasAPIKey: false,
		}, nil
	}

	httpResp, err := h.client.R().
		SetContext(ctx).
		SetQueryParam("api-key", h.apiKey).
		Get(h.baseURL + "/userInfo")

	if err != nil {
		return nil, SearchFailure("hunter", 0, "", RedactedRequestError("hunter quota request failed", err))
	}
	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	var envelope struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(httpResp.Body(), &envelope); err != nil {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), "hunter returned non-JSON quota response: "+SanitizeBody(httpResp.String()), err)
	}

	if envelope.Code != 200 {
		return nil, SearchFailure("hunter", statusFromCode(envelope.Code), envelope.Message, nil)
	}

	var data struct {
		RestFreePoint   int `json:"rest_free_point"`
		RestEquityPoint int `json:"rest_equity_point"`
	}
	trimmedData := bytes.TrimSpace(envelope.Data)
	if len(trimmedData) > 0 && !bytes.Equal(trimmedData, []byte("null")) {
		if err := json.Unmarshal(trimmedData, &data); err != nil {
			return nil, SearchFailure("hunter", httpResp.StatusCode(), "decode hunter quota data failed: "+err.Error(), err)
		}
	}

	return &QuotaStatus{
		Engine:        "hunter",
		HasAPIKey:     true,
		APIKeyBalance: float64(data.RestFreePoint + data.RestEquityPoint),
		BalanceKnown:  true,
		LastCheckTime: time.Now(),
	}, nil
}
