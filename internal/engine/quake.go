package engine

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// QuakeAdapter is the Quake engine adapter for v2.0
type QuakeAdapter struct {
	meta     EngineMeta
	apiKey   string
	baseURL  string
	client   *resty.Client
	authed   bool
	authMode AuthMode
	cookies  []CookieConfig
	session  sessionState
}

func quakeSuccessCode(code any) bool {
	switch value := code.(type) {
	case nil:
		return true
	case float64:
		return value == 0 || value == 200
	case int:
		return value == 0 || value == 200
	case string:
		value = strings.TrimSpace(value)
		return value == "0" || value == "200" || strings.EqualFold(value, "success")
	default:
		return false
	}
}

// quakeErrorStatus 把 Quake 的业务码还原成可用于分类的 HTTP 状态码。code 可能
// 是数字、数字字符串或 "Success"；只有落在 HTTP 状态区间里的码（401/403/429/
// 5xx）参与分类，其余交给 message，避免拿业务编号冒充 HTTP 状态。
func quakeErrorStatus(code any) int {
	switch value := code.(type) {
	case float64:
		return statusFromCode(int(value))
	case int:
		return statusFromCode(value)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return 0
		}
		return statusFromCode(parsed)
	default:
		return 0
	}
}

// NewQuakeAdapter creates a new Quake adapter
func NewQuakeAdapter(apiKey string) *QuakeAdapter {
	return &QuakeAdapter{
		meta: EngineMeta{
			Name:       "quake",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodAPIKey,
			RateLimit: RateLimitConfig{
				QPS:               5,
				RequestsPerMinute: 60,
				RequestsPerDay:    10000,
			},
			CostModel: CostModel{
				CostPerQuery: 1.5,
				CostPerAsset: 0.15,
				FreeQuota:    200,
			},
			Enabled: true,
		},
		apiKey:  apiKey,
		baseURL: "https://quake.360.net/api",
		client: resty.New().
			SetTimeout(30*time.Second).
			SetHeader("X-QuakeToken", apiKey),
		authed:   apiKey != "",
		authMode: AuthModeAPIKey,
	}
}

// NewQuakeAdapterWithCookie creates a new Quake adapter with Cookie auth
func NewQuakeAdapterWithCookie(cookies []CookieConfig) *QuakeAdapter {
	adapter := &QuakeAdapter{
		meta: EngineMeta{
			Name:       "quake",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodCookie,
			Enabled:    true,
		},
		baseURL:  "https://quake.360.net",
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

func (q *QuakeAdapter) Meta() EngineMeta {
	return q.meta
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《Quake查询语法及API文档》写成；官方平台语法会变，改这里之前先复核该文档。
func (q *QuakeAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name:           "360 Quake",
		PrecisionTiers: precisionTiers("quake"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `: (匹配)  AND / OR / NOT (也接受小写 and / or / not)  () (分组)  [N TO M] (区间)`,
			FieldFormat:     `field:value`,
			Quoting:         `文本值加双引号：app:"Apache"；端口这类数值不加引号：port:443（写成 port:"443" 会被拒）`,
			ExampleSimple:   `app:"Apache"`,
			ExampleCombined: `country_cn:"中国" AND NOT province_cn:"台湾省" AND app:"Apache"`,
			ExampleComplex:  `(port:443 OR port:8443) AND domain:"*.example.com" AND os:"Linux"`,
			Notes:           `分隔符是冒号不是等号，条件用 AND / OR / NOT 英文词连接，不认 && 和 ||。country_cn / province_cn / city_cn 收中文名，country: 收国家代码。response:"keyword" 搜响应正文，domain:"*.example.com" 支持通配，ip:"1.1.1.1/22" 支持 CIDR，port:[50 TO 60] 是端口区间。`,
		},
		SupportedFields: []string{"ip", "port", "transport", "hostname", "domain", "service", "app", "response", "os", "title", "headers", "server", "status_code", "cert", "country", "country_cn", "province", "province_cn", "city", "city_cn", "asn", "org", "isp", "is_ipv6", "icp_nature"},
		Strengths:       []string{"强大的服务识别能力", "丰富的协议支持", "位置信息精确"},
		RateLimit:       q.meta.RateLimit,
		CostModel:       q.meta.CostModel,
	}
}

func (q *QuakeAdapter) Authenticate(ctx context.Context) error {
	switch q.authMode {
	case AuthModeAPIKey:
		if q.apiKey == "" {
			return ErrAuthenticationFailed
		}
	case AuthModeCookie:
		if len(q.cookies) == 0 {
			return ErrAuthenticationFailed
		}
	}
	q.authed = true
	return nil
}

func (q *QuakeAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !q.authed {
		return nil, ErrAuthenticationFailed
	}

	switch q.authMode {
	case AuthModeAPIKey:
		return q.searchWithAPIKey(ctx, query, opts)
	case AuthModeCookie:
		return q.searchWithCookie(ctx, query, opts)
	default:
		return nil, fmt.Errorf("unsupported auth mode: %s", q.authMode)
	}
}

// searchWithAPIKey 使用 API Key 查询
func (q *QuakeAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	// start/size 描述的是上游翻页位置与页宽。过去这里用 MaxAssets 当 size，
	// 而 FOFA/Hunter 用 PageSize，同一个请求在不同引擎上抓的条数不一样。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	var resp struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
		Data    []struct {
			IP        string `json:"ip"`
			Port      int    `json:"port"`
			Transport string `json:"transport"`
			Service   struct {
				Name string `json:"name"`
				HTTP struct {
					Server string `json:"server"`
					Title  string `json:"title"`
					Host   string `json:"host"`
				} `json:"http"`
			} `json:"service"`
			Hostname string `json:"hostname"`
			CN       string `json:"location"`
			Time     string `json:"time"`
		} `json:"data"`
		Meta struct {
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
			Quota struct {
				Remain int `json:"remain"`
			} `json:"quota"`
		} `json:"meta"`
	}

	searchReq := map[string]interface{}{
		"query":        query,
		"start":        (page - 1) * pageSize,
		"size":         pageSize,
		"ignore_cache": false,
		"include":      []string{"service.http.title", "service.http.server", "service.http.host", "hostname", "location"},
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		SetBody(searchReq).
		SetResult(&resp).
		Post(q.baseURL + "/v3/search/quake_service")

	if err != nil {
		return nil, SearchFailure("quake", 0, "", RedactedRequestError("quake api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("quake", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if !quakeSuccessCode(resp.Code) {
		return nil, SearchFailure("quake", quakeErrorStatus(resp.Code), resp.Message, nil)
	}

	assets := q.parseResults(resp.Data)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Meta.Pagination.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"quake"},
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
func (q *QuakeAdapter) searchWithCookie(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	result, err := q.searchWithCookieRequest(ctx, query, opts)
	if err != nil {
		q.session.markFailure(err, time.Now())
		return nil, err
	}
	q.session.markSuccess(time.Now())
	return result, nil
}

// Channels 报浏览器登录态通道的状态，供健康检查区分"没配 Cookie"和"登录态已
// 失效"。
func (q *QuakeAdapter) Channels() []ChannelStatus {
	return cookieChannelStatus(len(q.cookies) > 0, &q.session)
}

// searchWithCookieRequest 使用 Cookie 查询（网页版 API）
func (q *QuakeAdapter) searchWithCookieRequest(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	var resp struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
		Data    []struct {
			IP        string `json:"ip"`
			Port      int    `json:"port"`
			Transport string `json:"transport"`
			Service   struct {
				Name string `json:"name"`
				HTTP struct {
					Server string `json:"server"`
					Title  string `json:"title"`
					Host   string `json:"host"`
				} `json:"http"`
			} `json:"service"`
			Hostname string `json:"hostname"`
			CN       string `json:"location"`
			Time     string `json:"time"`
		} `json:"data"`
		Meta struct {
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		} `json:"meta"`
	}

	searchReq := map[string]interface{}{
		"query":        query,
		"start":        (page - 1) * pageSize,
		"size":         pageSize,
		"ignore_cache": false,
		"include":      []string{"service.http.title", "service.http.server", "service.http.host", "hostname", "location"},
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		SetBody(searchReq).
		SetResult(&resp).
		Post(q.baseURL + "/api/v3/search/quake_service")

	if err != nil {
		return nil, SearchFailure("quake", 0, "", RedactedRequestError("quake web api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("quake", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if !quakeSuccessCode(resp.Code) {
		return nil, SearchFailure("quake", quakeErrorStatus(resp.Code), resp.Message, nil)
	}

	assets := q.parseResults(resp.Data)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Meta.Pagination.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"quake"},
			Channel:       "cookie",
			ExecutionTime: httpResp.Time(),
		},
		// Cookie 通道不经过 API 计费，因此没有可标的估算值。
	}
	result.FinishPagination()
	return result, nil
}

// parseResults 解析结果
func (q *QuakeAdapter) parseResults(data []struct {
	IP        string `json:"ip"`
	Port      int    `json:"port"`
	Transport string `json:"transport"`
	Service   struct {
		Name string `json:"name"`
		HTTP struct {
			Server string `json:"server"`
			Title  string `json:"title"`
			Host   string `json:"host"`
		} `json:"http"`
	} `json:"service"`
	Hostname string `json:"hostname"`
	CN       string `json:"location"`
	Time     string `json:"time"`
}) []*model.Asset {
	assets := make([]*model.Asset, 0, len(data))
	for _, r := range data {
		title := ""
		server := ""
		host := ""
		if r.Service.HTTP.Title != "" {
			title = r.Service.HTTP.Title
		}
		if r.Service.HTTP.Server != "" {
			server = r.Service.HTTP.Server
		}
		if r.Service.HTTP.Host != "" {
			host = r.Service.HTTP.Host
		}

		asset := &model.Asset{
			ID:       fmt.Sprintf("quake_%s_%d", r.IP, r.Port),
			IP:       r.IP,
			Port:     r.Port,
			Protocol: r.Transport,
			Server:   server,
			Title:    title,
			Host:     host,
			Source:   "quake",
			Sources:  []string{"quake"},
			Extra: map[string]interface{}{
				"hostname": r.Hostname,
				"location": r.CN,
				"time":     r.Time,
			},
		}
		assets = append(assets, asset)
	}
	return assets
}

func (q *QuakeAdapter) GetSearchURL(query string) string {
	return fmt.Sprintf("https://quake.360.net/quake/#/index?search=%s", query)
}

func (q *QuakeAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !q.authed {
		return &QuotaStatus{
			Engine:          "quake",
			HasAPIKey:       false,
			IsBrowserLogged: false,
		}, nil
	}

	// Cookie 模式不查询配额
	if q.authMode == AuthModeCookie {
		return &QuotaStatus{
			Engine:          "quake",
			HasAPIKey:       false,
			IsBrowserLogged: true,
			LastCheckTime:   time.Now(),
		}, nil
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Quota struct {
				Remain int `json:"remain"`
				Total  int `json:"total"`
			} `json:"quota"`
		} `json:"data"`
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		SetResult(&resp).
		Get(q.baseURL + "/v3/query/quakeToken")

	if err != nil {
		return nil, SearchFailure("quake", 0, "", RedactedRequestError("quake quota request failed", err))
	}
	// 非 200 时响应体里没有余额：过去这里不看状态码，503 会被解析成
	// remain=0，再被上层当成"额度耗尽"。查不到就是未知。
	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("quake", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if !quakeSuccessCode(resp.Code) {
		return nil, SearchFailure("quake", quakeErrorStatus(resp.Code), resp.Message, nil)
	}

	return &QuotaStatus{
		Engine:          "quake",
		HasAPIKey:       true,
		APIKeyBalance:   float64(resp.Data.Quota.Remain),
		BalanceKnown:    true,
		IsBrowserLogged: false,
		LastCheckTime:   time.Now(),
	}, nil
}

func (q *QuakeAdapter) IsAuthenticated() bool {
	return q.authed
}

func (q *QuakeAdapter) GetAuthMode() AuthMode {
	return q.authMode
}

// SetProxy configures an HTTP proxy for the Quake adapter's client.
func (q *QuakeAdapter) SetProxy(proxyURL string) {
	if proxyURL != "" {
		q.client.SetProxy(proxyURL)
	}
}
