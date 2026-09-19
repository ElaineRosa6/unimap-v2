package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// HunterAdapter is the Hunter engine adapter for v2.0
type HunterAdapter struct {
	meta     EngineMeta
	apiKey   string
	baseURL  string
	client   *resty.Client
	authed   bool
	authMode AuthMode
	cookies  []CookieConfig
	session  sessionState
}

// NewHunterAdapter creates a new Hunter adapter
func NewHunterAdapter(apiKey string) *HunterAdapter {
	return &HunterAdapter{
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
		apiKey:   apiKey,
		baseURL:  "https://hunter.qianxin.com/openApi",
		client:   resty.New().SetTimeout(30 * time.Second),
		authed:   apiKey != "",
		authMode: AuthModeAPIKey,
	}
}

// NewHunterAdapterWithCookie creates a new Hunter adapter with Cookie auth
func NewHunterAdapterWithCookie(cookies []CookieConfig) *HunterAdapter {
	adapter := &HunterAdapter{
		meta: EngineMeta{
			Name:       "hunter",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodCookie,
			Enabled:    true,
		},
		baseURL:  "https://hunter.qianxin.com",
		client:   resty.New().SetTimeout(30 * time.Second),
		authed:   len(cookies) > 0,
		authMode: AuthModeCookie,
		cookies:  cookies,
	}

	// 设置 Cookie
	if len(cookies) > 0 {
		cookieJar := &cookieJar{cookies: make(map[string][]*http.Cookie)}
		for _, c := range cookies {
			cookieJar.cookies[c.Domain] = append(cookieJar.cookies[c.Domain], toHTTPCookie(c))
		}
		adapter.client.SetCookieJar(cookieJar)
	}

	return adapter
}

func (h *HunterAdapter) Meta() EngineMeta {
	return h.meta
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
		},
		SupportedFields: []string{"ip", "ip.port", "ip.port_count", "ip.country", "ip.province", "ip.city", "ip.asn", "ip.org", "ip.isp", "domain", "domain.suffix", "web.title", "web.body", "web.header", "web.status_code", "protocol", "protocol.banner", "header.server", "app.name", "cert", "icp"},
		Strengths:       []string{"ICP备案查询", "企业信息关联", "组件指纹识别"},
		RateLimit:       h.meta.RateLimit,
		CostModel:       h.meta.CostModel,
	}
}

func (h *HunterAdapter) Authenticate(ctx context.Context) error {
	switch h.authMode {
	case AuthModeAPIKey:
		if h.apiKey == "" {
			return ErrAuthenticationFailed
		}
	case AuthModeCookie:
		if len(h.cookies) == 0 {
			return ErrAuthenticationFailed
		}
	}
	h.authed = true
	return nil
}

func (h *HunterAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !h.authed {
		return nil, ErrAuthenticationFailed
	}

	switch h.authMode {
	case AuthModeAPIKey:
		return h.searchWithAPIKey(ctx, query, opts)
	case AuthModeCookie:
		return h.searchWithCookie(ctx, query, opts)
	default:
		return nil, fmt.Errorf("unsupported auth mode: %s", h.authMode)
	}
}

// searchWithAPIKey 使用 API Key 查询
func (h *HunterAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	// page_size 是上游页宽，只能来自 PageSize；MaxAssets 是调用方的总量
	// 预算，只约束一页抓多少，不替换 PageSize。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Total int `json:"total"`
			Arr   []struct {
				URL            string `json:"url"`
				IP             string `json:"ip"`
				Port           int    `json:"port"`
				Protocol       string `json:"protocol"`
				Title          string `json:"title"`
				Company        string `json:"company"`
				Component      string `json:"component"`
				IcpName        string `json:"icp_name"`
				IcpNumber      string `json:"icp_number"`
				Banner         string `json:"banner"`
				Domain         string `json:"domain"`
				Number         string `json:"number"`
				Country        string `json:"country"`
				Province       string `json:"province"`
				City           string `json:"city"`
				UpdatedAt      string `json:"updated_at"`
				IsRisk         string `json:"is_risk"`
				IsRiskProtocol string `json:"is_risk_protocol"`
			} `json:"arr"`
			ConsumeQuota json.RawMessage `json:"consume_quota"`
			RestQuota    json.RawMessage `json:"rest_quota"`
			SyntaxPrompt string          `json:"syntax_prompt"`
		} `json:"data"`
	}

	httpReq := h.client.R().
		SetContext(ctx).
		SetQueryParam("search", queryBase64).
		SetQueryParam("api-key", h.apiKey).
		SetQueryParam("page", fmt.Sprintf("%d", page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", pageSize)).
		SetQueryParam("is_web", "3").
		SetResult(&resp)

	httpResp, err := httpReq.Get(h.baseURL + "/search")
	if err != nil {
		return nil, SearchFailure("hunter", 0, "", RedactedRequestError("hunter api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Code != 200 {
		return nil, SearchFailure("hunter", statusFromCode(resp.Code), resp.Message, nil)
	}

	assets := h.parseResults(resp.Data.Arr)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Data.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"hunter"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
		// Hunter 在搜索响应里直接回了自己口径的消耗计数，照原样记录；没有
		// 解析出任何计数时留作显式未知，不从配置单价推算。
		Cost: hunterCost(resp.Data.ConsumeQuota, resp.Data.RestQuota),
	}
	result.FinishPagination()
	return result, nil
}

// searchWithCookie 在网页版接口外面记一层登录态证据：上游接受这份 Cookie 就
// 清掉过期标记，明确拒绝就留下证据。空结果不能证明登录态有效，所以只有明确
// 拒绝才会标记过期。
func (h *HunterAdapter) searchWithCookie(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	result, err := h.searchWithCookieRequest(ctx, query, opts)
	if err != nil {
		h.session.markFailure(err, time.Now())
		return nil, err
	}
	h.session.markSuccess(time.Now())
	return result, nil
}

// Channels 报浏览器登录态通道的状态，供健康检查区分"没配 Cookie"和"登录态已
// 失效"。
func (h *HunterAdapter) Channels() []ChannelStatus {
	return cookieChannelStatus(len(h.cookies) > 0, &h.session)
}

// searchWithCookieRequest 使用 Cookie 查询（网页版 API）
func (h *HunterAdapter) searchWithCookieRequest(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Total int `json:"total"`
			Arr   []struct {
				URL            string `json:"url"`
				IP             string `json:"ip"`
				Port           int    `json:"port"`
				Protocol       string `json:"protocol"`
				Title          string `json:"title"`
				Company        string `json:"company"`
				Component      string `json:"component"`
				IcpName        string `json:"icp_name"`
				IcpNumber      string `json:"icp_number"`
				Banner         string `json:"banner"`
				Domain         string `json:"domain"`
				Number         string `json:"number"`
				Country        string `json:"country"`
				Province       string `json:"province"`
				City           string `json:"city"`
				UpdatedAt      string `json:"updated_at"`
				IsRisk         string `json:"is_risk"`
				IsRiskProtocol string `json:"is_risk_protocol"`
			} `json:"arr"`
			ConsumeQuota json.RawMessage `json:"consume_quota"`
			RestQuota    json.RawMessage `json:"rest_quota"`
			SyntaxPrompt string          `json:"syntax_prompt"`
		} `json:"data"`
	}

	httpReq := h.client.R().
		SetContext(ctx).
		SetQueryParam("search", queryBase64).
		SetQueryParam("page", fmt.Sprintf("%d", page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", pageSize)).
		SetQueryParam("is_web", "3").
		SetResult(&resp)

	// 网页版 API 端点
	httpResp, err := httpReq.Get(h.baseURL + "/openApi/search")
	if err != nil {
		return nil, SearchFailure("hunter", 0, "", RedactedRequestError("hunter web api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Code != 200 {
		return nil, SearchFailure("hunter", statusFromCode(resp.Code), resp.Message, nil)
	}

	assets := h.parseResults(resp.Data.Arr)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Data.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"hunter"},
			Channel:       "cookie",
			ExecutionTime: httpResp.Time(),
		},
		Cost: hunterCost(resp.Data.ConsumeQuota, resp.Data.RestQuota),
	}
	result.FinishPagination()
	return result, nil
}

// parseResults 解析结果
func (h *HunterAdapter) parseResults(arr []struct {
	URL            string `json:"url"`
	IP             string `json:"ip"`
	Port           int    `json:"port"`
	Protocol       string `json:"protocol"`
	Title          string `json:"title"`
	Company        string `json:"company"`
	Component      string `json:"component"`
	IcpName        string `json:"icp_name"`
	IcpNumber      string `json:"icp_number"`
	Banner         string `json:"banner"`
	Domain         string `json:"domain"`
	Number         string `json:"number"`
	Country        string `json:"country"`
	Province       string `json:"province"`
	City           string `json:"city"`
	UpdatedAt      string `json:"updated_at"`
	IsRisk         string `json:"is_risk"`
	IsRiskProtocol string `json:"is_risk_protocol"`
}) []*model.Asset {
	assets := make([]*model.Asset, 0, len(arr))
	for _, r := range arr {
		asset := &model.Asset{
			ID:       fmt.Sprintf("hunter_%s_%d", r.IP, r.Port),
			IP:       r.IP,
			Port:     r.Port,
			Protocol: r.Protocol,
			URL:      r.URL,
			Title:    r.Title,
			Banner:   r.Banner,
			Source:   "hunter",
			Sources:  []string{"hunter"},
			Extra: map[string]interface{}{
				"country":    r.Country,
				"province":   r.Province,
				"city":       r.City,
				"domain":     r.Domain,
				"company":    r.Company,
				"component":  r.Component,
				"updated_at": r.UpdatedAt,
			},
		}
		assets = append(assets, asset)
	}
	return assets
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
			Engine:          "hunter",
			HasAPIKey:       false,
			IsBrowserLogged: false,
		}, nil
	}

	// Cookie 模式不查询配额
	if h.authMode == AuthModeCookie {
		return &QuotaStatus{
			Engine:          "hunter",
			HasAPIKey:       false,
			IsBrowserLogged: true,
			LastCheckTime:   time.Now(),
		}, nil
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			RestFreePoint   int `json:"rest_free_point"`
			RestEquityPoint int `json:"rest_equity_point"`
		} `json:"data"`
	}

	httpResp, err := h.client.R().
		SetContext(ctx).
		SetQueryParam("api-key", h.apiKey).
		SetResult(&resp).
		Get(h.baseURL + "/userInfo")

	if err != nil {
		return nil, SearchFailure("hunter", 0, "", RedactedRequestError("hunter quota request failed", err))
	}
	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("hunter", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Code != 200 {
		return nil, SearchFailure("hunter", statusFromCode(resp.Code), resp.Message, nil)
	}

	return &QuotaStatus{
		Engine:          "hunter",
		HasAPIKey:       true,
		APIKeyBalance:   float64(resp.Data.RestFreePoint + resp.Data.RestEquityPoint),
		BalanceKnown:    true,
		IsBrowserLogged: false,
		LastCheckTime:   time.Now(),
	}, nil
}

func (h *HunterAdapter) IsAuthenticated() bool {
	return h.authed
}

func (h *HunterAdapter) GetAuthMode() AuthMode {
	return h.authMode
}

// SetProxy configures an HTTP proxy for the Hunter adapter's client.
func (h *HunterAdapter) SetProxy(proxyURL string) {
	if proxyURL != "" {
		h.client.SetProxy(proxyURL)
	}
}
