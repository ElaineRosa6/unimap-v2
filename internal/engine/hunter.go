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
		Name: "Hunter",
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

	maxAssets := opts.MaxAssets
	if maxAssets <= 0 {
		maxAssets = 100
	}
	if maxAssets > 10000 {
		maxAssets = 10000
	}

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
		SetQueryParam("page", fmt.Sprintf("%d", opts.Page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", opts.PageSize)).
		SetQueryParam("is_web", "3").
		SetResult(&resp)

	httpResp, err := httpReq.Get(h.baseURL + "/search")
	if err != nil {
		return nil, RedactedRequestError("hunter api request failed", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("hunter api returned status %d", httpResp.StatusCode())
	}

	if resp.Code != 200 {
		return nil, fmt.Errorf("hunter api error: %s", resp.Message)
	}

	assets := h.parseResults(resp.Data.Arr)

	return &SearchResult{
		Assets: assets,
		Total:  resp.Data.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"hunter"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"hunter": float64(len(assets)) * h.meta.CostModel.CostPerAsset,
		},
	}, nil
}

// searchWithCookie 使用 Cookie 查询（网页版 API）
func (h *HunterAdapter) searchWithCookie(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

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
		SetQueryParam("page", fmt.Sprintf("%d", opts.Page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", opts.PageSize)).
		SetQueryParam("is_web", "3").
		SetResult(&resp)

	// 网页版 API 端点
	httpResp, err := httpReq.Get(h.baseURL + "/openApi/search")
	if err != nil {
		return nil, RedactedRequestError("hunter web api request failed", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("hunter web api returned status %d", httpResp.StatusCode())
	}

	if resp.Code != 200 {
		return nil, fmt.Errorf("hunter web api error: %s", resp.Message)
	}

	assets := h.parseResults(resp.Data.Arr)

	return &SearchResult{
		Assets: assets,
		Total:  resp.Data.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"hunter"},
			Channel:       "cookie",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"hunter": 0, // Cookie 模式不消耗配额
		},
	}, nil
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
		return nil, RedactedRequestError("hunter quota request failed", err)
	}
	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("hunter quota api returned status %d", httpResp.StatusCode())
	}

	if resp.Code != 200 {
		return nil, fmt.Errorf("hunter quota query failed: %s", resp.Message)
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
