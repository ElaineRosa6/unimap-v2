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
	meta    EngineMeta
	apiKey  string
	email   string
	baseURL string
	client  *resty.Client
	authed  bool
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
		apiKey:  apiKey,
		email:   email,
		baseURL: baseURL,
		client:  resty.New().SetTimeout(30 * time.Second),
		authed:  apiKey != "" && (!requiresEmail || email != ""),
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
	// 只有 API Key 一种凭据来源：Cookie/浏览器登录态通道不在这台引擎上提供。
	if f.apiKey == "" || (FofaRequiresEmail(f.baseURL) && f.email == "") {
		return ErrAuthenticationFailed
	}
	f.authed = true
	return nil
}

// Search executes a search query (receives engine-native syntax)
func (f *FofaAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !f.authed {
		return nil, ErrAuthenticationFailed
	}

	return f.searchWithAPIKey(ctx, query, opts)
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
			Engine:    "fofa",
			HasAPIKey: false,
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
		Engine:        "fofa",
		HasAPIKey:     true,
		APIKeyBalance: float64(resp.Fcoin),
		BalanceKnown:  true,
		LastCheckTime: time.Now(),
	}, nil
}

// IsAuthenticated checks auth status
func (f *FofaAdapter) IsAuthenticated() bool {
	return f.authed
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
