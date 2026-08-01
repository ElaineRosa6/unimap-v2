package engine

import (
	"context"
	"fmt"
	"net/http"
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

// NewQuakeAdapter creates a new Quake adapter
func NewQuakeAdapter(apiKey string) *QuakeAdapter {
	return &QuakeAdapter{
		meta: EngineMeta{
			Name:       "quake",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodAPIKey,
			QuerySyntax: `Supports: ip, port, transport, service, os, hostname, domain, cert, body, header, title, etc.
Examples: ip:"1.2.3.4", port:80, service:http, title="login", country:"CN"`,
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

func (q *QuakeAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name: "360 Quake",
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `ip, port, transport, service, os, hostname, domain, cert, body, header, title, country, province, city`,
			FieldFormat:     `field:"value"`,
			ExampleSimple:   `service:"HTTP"`,
			ExampleCombined: `service:"HTTP" && port:80 && country:"CN"`,
			Notes:           "Quake uses DSL (Domain Specific Language), supports logical operators, wildcards, and regular expressions",
		},
		SupportedFields: []string{"ip", "port", "transport", "service", "os", "hostname", "domain", "cert", "body", "header", "title", "country", "province", "city"},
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
	maxAssets := opts.MaxAssets
	if maxAssets <= 0 {
		maxAssets = 100
	}
	if maxAssets > 10000 {
		maxAssets = 10000
	}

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
		"start":        (opts.Page - 1) * opts.PageSize,
		"size":         maxAssets,
		"ignore_cache": false,
		"include":      []string{"service.http.title", "service.http.server", "service.http.host", "hostname", "location"},
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		SetBody(searchReq).
		SetResult(&resp).
		Post(q.baseURL + "/v3/search/quake_service")

	if err != nil {
		return nil, fmt.Errorf("quake api request failed: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("quake api returned status %d: %s", httpResp.StatusCode(), SanitizeBody(httpResp.String()))
	}

	if !quakeSuccessCode(resp.Code) {
		return nil, fmt.Errorf("quake api error: %s", resp.Message)
	}

	assets := q.parseResults(resp.Data)

	return &SearchResult{
		Assets: assets,
		Total:  resp.Meta.Pagination.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"quake"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"quake": float64(len(assets)) * q.meta.CostModel.CostPerAsset,
		},
	}, nil
}

// searchWithCookie 使用 Cookie 查询（网页版 API）
func (q *QuakeAdapter) searchWithCookie(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	maxAssets := opts.MaxAssets
	if maxAssets <= 0 {
		maxAssets = 100
	}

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
		"start":        (opts.Page - 1) * opts.PageSize,
		"size":         maxAssets,
		"ignore_cache": false,
		"include":      []string{"service.http.title", "service.http.server", "service.http.host", "hostname", "location"},
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		SetBody(searchReq).
		SetResult(&resp).
		Post(q.baseURL + "/api/v3/search/quake_service")

	if err != nil {
		return nil, fmt.Errorf("quake web api request failed: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("quake web api returned status %d: %s", httpResp.StatusCode(), SanitizeBody(httpResp.String()))
	}

	if !quakeSuccessCode(resp.Code) {
		return nil, fmt.Errorf("quake web api error: %s", resp.Message)
	}

	assets := q.parseResults(resp.Data)

	return &SearchResult{
		Assets: assets,
		Total:  resp.Meta.Pagination.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"quake"},
			Channel:       "cookie",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"quake": 0, // Cookie 模式不消耗配额
		},
	}, nil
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

	_, err := q.client.R().
		SetContext(ctx).
		SetResult(&resp).
		Get(q.baseURL + "/v3/query/quakeToken")

	if err != nil {
		return nil, err
	}

	if resp.Code != 0 {
		return nil, fmt.Errorf("quake quota query failed: %s", resp.Message)
	}

	return &QuotaStatus{
		Engine:          "quake",
		HasAPIKey:       true,
		APIKeyBalance:   float64(resp.Data.Quota.Remain),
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
