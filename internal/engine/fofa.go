package engine

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// FofaAdapter is the FOFA engine adapter for v2.0
type FofaAdapter struct {
	meta     EngineMeta
	apiKey   string
	email    string
	baseURL  string
	client   *resty.Client
	authed   bool
	authMode AuthMode
	cookies  []CookieConfig
	session  sessionState
}

// CookieConfig Cookie 配置
type CookieConfig struct {
	Name     string `yaml:"name" json:"name"`
	Value    string `yaml:"value" json:"value"`
	Domain   string `yaml:"domain" json:"domain"`
	Path     string `yaml:"path" json:"path"`
	HTTPOnly bool   `yaml:"http_only" json:"http_only"`
	Secure   bool   `yaml:"secure" json:"secure"`
}

// NewFofaAdapter creates a new FOFA adapter
func NewFofaAdapter(apiKey, email string) *FofaAdapter {
	return NewFofaAdapterWithBaseURL(apiKey, email, "https://fofa.info")
}

// NewFofaAdapterWithBaseURL creates an API adapter for either the official
// FOFA endpoint or a compatible third-party endpoint.
func NewFofaAdapterWithBaseURL(apiKey, email, baseURL string) *FofaAdapter {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://fofa.info"
	}
	if !strings.HasSuffix(baseURL, "/api") {
		baseURL += "/api"
	}
	requiresEmail := FofaRequiresEmail(baseURL)
	return &FofaAdapter{
		meta: EngineMeta{
			Name:       "fofa",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodAPIKey,
			RateLimit: RateLimitConfig{
				QPS:               5,
				RequestsPerMinute: 60,
				RequestsPerDay:    10000,
			},
			CostModel: CostModel{
				CostPerQuery: 1.0,
				CostPerAsset: 0.1,
				FreeQuota:    100,
			},
			Enabled: true,
		},
		apiKey:   apiKey,
		email:    email,
		baseURL:  baseURL,
		client:   resty.New().SetTimeout(30 * time.Second),
		authed:   apiKey != "" && (!requiresEmail || email != ""),
		authMode: AuthModeAPIKey,
	}
}

// FofaRequiresEmail reports whether baseURL points to the official FOFA
// service. Official fofa.info hosts require an account email; compatible
// third-party endpoints authenticate with the API key alone.
func FofaRequiresEmail(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Hostname() == "" {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return host == "fofa.info" || strings.HasSuffix(host, ".fofa.info")
}

// NewFofaAdapterWithCookie creates a new FOFA adapter with Cookie auth
func NewFofaAdapterWithCookie(cookies []CookieConfig) *FofaAdapter {
	adapter := &FofaAdapter{
		meta: EngineMeta{
			Name:       "fofa",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodCookie,
			Enabled:    true,
		},
		baseURL:  "https://fofa.info",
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

// NewFofaAdapterWithBrowserCookies uses cookies exported from an authenticated browser session.
func NewFofaAdapterWithBrowserCookies(cookies []CookieConfig) *FofaAdapter {
	adapter := NewFofaAdapterWithCookie(cookies)
	adapter.authMode = AuthModeBrowser
	adapter.meta.AuthMethod = AuthMethodCookie
	return adapter
}

// Meta returns engine metadata
func (f *FofaAdapter) Meta() EngineMeta {
	return f.meta
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《FOFA查询语法及API文档》写成；官方平台语法会变，改这里之前先复核该文档。
func (f *FofaAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name: "FOFA",
		// PrecisionTiers 把"哪种写法值得信"和"语法怎么写"分开摆出来：同一个引擎
		// 里 domain: 和裸词搜索的误报率能差两个数量级。
		PrecisionTiers: precisionTiers("fofa"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `= (匹配)  == (精确)  != (排除)  && (AND)  || (OR)  () (分组)  after= before= (时间)`,
			FieldFormat:     `field="value"`,
			Quoting:         `值一律加双引号，端口和状态码也一样：port="443"、status_code="200"`,
			ExampleSimple:   `title="login"`,
			ExampleCombined: `title="login" && country="CN" && port="443"`,
			ExampleComplex:  `(port="80" || port="443") && server="nginx" && country!="CN"`,
			Notes:           `条件用 && / || / != 连接，括号改优先级。ip= 和 domain= 支持 CIDR 与通配；after="2026-01-01" / before="2026-08-01" 限定时间；icon_hash= 找同款图标。适配器会替你 base64 编码，直接传明文查询即可。`,
		},
		SupportedFields: []string{"ip", "host", "domain", "port", "protocol", "asn", "org", "isp", "country", "country_name", "region", "city", "title", "header", "body", "server", "status_code", "icon_hash", "product", "banner", "cert", "os", "app", "after", "before"},
		Strengths:       []string{"Large asset coverage", "Web fingerprinting", "SSL certificate search", "Header/body search"},
		RateLimit:       f.meta.RateLimit,
		CostModel:       f.meta.CostModel,
	}
}

// Authenticate initializes authentication
func (f *FofaAdapter) Authenticate(ctx context.Context) error {
	switch f.authMode {
	case AuthModeAPIKey:
		if f.apiKey == "" || (FofaRequiresEmail(f.baseURL) && f.email == "") {
			return ErrAuthenticationFailed
		}
	case AuthModeCookie:
		if len(f.cookies) == 0 {
			return ErrAuthenticationFailed
		}
	case AuthModeBrowser:
		if len(f.cookies) == 0 {
			return ErrAuthenticationFailed
		}
	}
	f.authed = true
	return nil
}

// Search executes a search query (receives engine-native syntax)
func (f *FofaAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !f.authed {
		return nil, ErrAuthenticationFailed
	}

	switch f.authMode {
	case AuthModeAPIKey:
		return f.searchWithAPIKey(ctx, query, opts)
	case AuthModeCookie, AuthModeBrowser:
		return f.searchWithCookie(ctx, query, opts)
	default:
		return nil, fmt.Errorf("unsupported auth mode: %s", f.authMode)
	}
}

// searchWithAPIKey 使用 API Key 查询
func (f *FofaAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	// size 是上游页宽，只能来自 PageSize；MaxAssets 是调用方的总量预算，
	// 只在这里约束一页抓多少，不能替换 PageSize。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	var resp struct {
		Error   bool       `json:"error"`
		ErrMsg  string     `json:"errmsg"`
		Size    int        `json:"size"`
		Results [][]string `json:"results"`
	}

	httpReq := f.client.R().
		SetContext(ctx).
		SetQueryParam("qbase64", queryBase64).
		SetQueryParam("key", f.apiKey).
		SetQueryParam("page", fmt.Sprintf("%d", page)).
		SetQueryParam("size", fmt.Sprintf("%d", pageSize)).
		SetQueryParam("fields", "ip,port,protocol,host,title,server,header,country_name,region,city").
		SetResult(&resp)
	if f.email != "" {
		httpReq.SetQueryParam("email", f.email)
	}

	httpResp, err := httpReq.Get(f.baseURL + "/v1/search/all")
	if err != nil {
		return nil, SearchFailure("fofa", 0, "", RedactedRequestError("fofa api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("fofa", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Error {
		return nil, BusinessFailure("fofa", resp.ErrMsg)
	}

	assets := f.parseResults(resp.Results)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Size,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"fofa"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
	}
	result.FinishPagination()
	return result, nil
}

// searchWithCookie 在网页版接口外面记一层登录态证据：上游接受这份 Cookie 就
// 清掉过期标记，明确拒绝就留下证据。空结果不能证明登录态有效，所以只有明确
// 拒绝才会标记过期。
func (f *FofaAdapter) searchWithCookie(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	result, err := f.searchWithCookieRequest(ctx, query, opts)
	if err != nil {
		f.session.markFailure(err, time.Now())
		return nil, err
	}
	f.session.markSuccess(time.Now())
	return result, nil
}

// Channels 报浏览器登录态通道的状态，供健康检查区分"没配 Cookie"和"登录态已
// 失效"。
func (f *FofaAdapter) Channels() []ChannelStatus {
	return cookieChannelStatus(len(f.cookies) > 0, &f.session)
}

// searchWithCookieRequest 使用 Cookie 查询（网页版 API）
func (f *FofaAdapter) searchWithCookieRequest(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	// 使用网页版 API（不需要 API Key）
	var resp struct {
		Error   bool       `json:"error"`
		ErrMsg  string     `json:"errmsg"`
		Size    int        `json:"size"`
		Results [][]string `json:"results"`
	}

	httpReq := f.client.R().
		SetContext(ctx).
		SetQueryParam("qbase64", queryBase64).
		SetQueryParam("page", fmt.Sprintf("%d", page)).
		SetQueryParam("size", fmt.Sprintf("%d", pageSize)).
		SetQueryParam("fields", "ip,port,protocol,host,title,server,header,country_name,region,city").
		SetResult(&resp)

	// 网页版 API 端点
	httpResp, err := httpReq.Get(f.baseURL + "/api/v1/search/all")
	if err != nil {
		return nil, SearchFailure("fofa", 0, "", RedactedRequestError("fofa web api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("fofa", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Error {
		return nil, BusinessFailure("fofa", resp.ErrMsg)
	}

	assets := f.parseResults(resp.Results)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Size,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"fofa"},
			Channel:       "cookie",
			ExecutionTime: httpResp.Time(),
		},
		// Cookie 通道不经过 API 计费，因此没有可标的估算值。
	}
	result.FinishPagination()
	return result, nil
}

// parseResults 解析结果
func (f *FofaAdapter) parseResults(results [][]string) []*model.Asset {
	assets := make([]*model.Asset, 0, len(results))
	for _, r := range results {
		if len(r) < 10 {
			continue
		}

		asset := &model.Asset{
			IP:       r[0],
			Port:     parseInt(r[1]),
			Protocol: r[2],
			URL:      r[3],
			Title:    r[4],
			Server:   r[5],
			Header:   r[6],
			Source:   "fofa",
			Sources:  []string{"fofa"},
			Banner:   r[6],
			Extra: map[string]interface{}{
				"country": r[7],
				"region":  r[8],
				"city":    r[9],
			},
		}

		if asset.Port == 0 {
			asset.Port = extractPortFromURL(asset.URL)
		}

		assets = append(assets, asset)
	}
	return assets
}

// GetSearchURL returns the web search URL
func (f *FofaAdapter) GetSearchURL(query string) string {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))
	return fmt.Sprintf("https://fofa.info/result?qbase64=%s", queryBase64)
}

// GetQuota returns quota status
func (f *FofaAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !f.authed {
		return &QuotaStatus{
			Engine:          "fofa",
			HasAPIKey:       false,
			IsBrowserLogged: false,
		}, nil
	}

	// Cookie 模式不查询配额
	if f.authMode == AuthModeCookie || f.authMode == AuthModeBrowser {
		return &QuotaStatus{
			Engine:          "fofa",
			HasAPIKey:       false,
			IsBrowserLogged: true,
			LastCheckTime:   time.Now(),
		}, nil
	}

	var resp struct {
		Error  bool   `json:"error"`
		ErrMsg string `json:"errmsg"`
		Fcoin  int    `json:"fcoin"`
	}

	httpReq := f.client.R().
		SetContext(ctx).
		SetQueryParam("key", f.apiKey).
		SetResult(&resp)
	if f.email != "" {
		httpReq.SetQueryParam("email", f.email)
	}
	httpResp, err := httpReq.Get(f.baseURL + "/v1/info/my")

	if err != nil {
		return nil, SearchFailure("fofa", 0, "", RedactedRequestError("fofa quota request failed", err))
	}

	// 非 200 时响应体不会给出余额，此时返回错误表示"未知"：过去这里不检查
	// 状态码，503 会被解析成 fcoin=0，再被上层短路成"额度耗尽"。
	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("fofa", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Error {
		return nil, BusinessFailure("fofa", resp.ErrMsg)
	}

	return &QuotaStatus{
		Engine:          "fofa",
		HasAPIKey:       true,
		APIKeyBalance:   float64(resp.Fcoin),
		BalanceKnown:    true,
		IsBrowserLogged: false,
		LastCheckTime:   time.Now(),
	}, nil
}

// IsAuthenticated checks auth status
func (f *FofaAdapter) IsAuthenticated() bool {
	return f.authed
}

// GetAuthMode returns the current auth mode
func (f *FofaAdapter) GetAuthMode() AuthMode {
	return f.authMode
}

// AuthMode 认证模式
type AuthMode string

const (
	AuthModeAPIKey  AuthMode = "api_key"
	AuthModeCookie  AuthMode = "cookie"
	AuthModeBrowser AuthMode = "browser"
)

// cookieJar implements http.CookieJar
type cookieJar struct {
	cookies map[string][]*http.Cookie
}

func toHTTPCookie(c CookieConfig) *http.Cookie {
	path := c.Path
	if path == "" {
		path = "/"
	}
	return &http.Cookie{
		Name:     c.Name,
		Value:    c.Value,
		Domain:   c.Domain,
		Path:     path,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

func (j *cookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.cookies[u.Host] = cookies
}

func (j *cookieJar) Cookies(u *url.URL) []*http.Cookie {
	result := append([]*http.Cookie(nil), j.cookies[u.Host]...)
	for configuredDomain, cookies := range j.cookies {
		if configuredDomain == u.Host {
			continue
		}
		domain := strings.TrimPrefix(configuredDomain, ".")
		if domain == u.Host || strings.HasSuffix(u.Host, "."+domain) {
			result = append(result, cookies...)
		}
	}
	return result
}

// Helper functions
func parseInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func extractPortFromURL(rawURL string) int {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Port() == "" {
		return 0
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		return 0
	}
	return port
}

// SetProxy configures an HTTP proxy for the FOFA adapter's client.
func (f *FofaAdapter) SetProxy(proxyURL string) {
	if proxyURL != "" {
		f.client.SetProxy(proxyURL)
	}
}
