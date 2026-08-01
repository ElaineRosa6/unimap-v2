package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// ZoomEyeAdapter is the ZoomEye engine adapter for v2.0
type ZoomEyeAdapter struct {
	meta     EngineMeta
	apiKey   string
	baseURL  string
	client   *resty.Client
	authed   bool
	authMode AuthMode
	cookies  []CookieConfig
}

// NewZoomEyeAdapter creates a new ZoomEye adapter
func NewZoomEyeAdapter(apiKey string) *ZoomEyeAdapter {
	return &ZoomEyeAdapter{
		meta: EngineMeta{
			Name:       "zoomeye",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodAPIKey,
			QuerySyntax: `Supports: ip, port, service, os, app, device, type, city, country, timestamp, etc.
Examples: ip:"1.2.3.4", port:80, service:http, app:"nginx", country:"CN"`,
			RateLimit: RateLimitConfig{
				QPS:               3,
				RequestsPerMinute: 30,
				RequestsPerDay:    5000,
			},
			CostModel: CostModel{
				CostPerQuery: 2.0,
				CostPerAsset: 0.2,
				FreeQuota:    50,
			},
			Enabled: true,
		},
		apiKey:  apiKey,
		baseURL: "https://api.zoomeye.org",
		client: resty.New().
			SetTimeout(30*time.Second).
			SetHeader("API-KEY", apiKey),
		authed:   apiKey != "",
		authMode: AuthModeAPIKey,
	}
}

// NewZoomEyeAdapterWithCookie creates a new ZoomEye adapter with Cookie auth
func NewZoomEyeAdapterWithCookie(cookies []CookieConfig) *ZoomEyeAdapter {
	adapter := &ZoomEyeAdapter{
		meta: EngineMeta{
			Name:       "zoomeye",
			Type:       EngineTypeBoth,
			AuthMethod: AuthMethodCookie,
			Enabled:    true,
		},
		baseURL:  "https://www.zoomeye.org",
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

func (z *ZoomEyeAdapter) Meta() EngineMeta {
	return z.meta
}

func (z *ZoomEyeAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name: "ZoomEye",
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `ip, port, service, os, app, device, type, city, country, timestamp, hostname, vul, after, before`,
			FieldFormat:     `field:value or field:"value"`,
			ExampleSimple:   `app:"nginx"`,
			ExampleCombined: `app:"nginx" && country:CN && port:80`,
			Notes:           "ZoomEye uses custom syntax, supports logical operators (AND, OR), wildcards, and date ranges",
		},
		SupportedFields: []string{"ip", "port", "service", "os", "app", "device", "type", "city", "country", "timestamp", "hostname", "banner", "vuln"},
		Strengths:       []string{"漏洞数据关联", "Web应用指纹", "IoT设备搜索", "历史数据查询"},
		RateLimit:       z.meta.RateLimit,
		CostModel:       z.meta.CostModel,
	}
}

func (z *ZoomEyeAdapter) Authenticate(ctx context.Context) error {
	switch z.authMode {
	case AuthModeAPIKey:
		if z.apiKey == "" {
			return ErrAuthenticationFailed
		}
	case AuthModeCookie:
		if len(z.cookies) == 0 {
			return ErrAuthenticationFailed
		}
	}
	z.authed = true
	return nil
}

func (z *ZoomEyeAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !z.authed {
		return nil, ErrAuthenticationFailed
	}

	switch z.authMode {
	case AuthModeAPIKey:
		return z.searchWithAPIKey(ctx, query, opts)
	case AuthModeCookie:
		return z.searchWithCookie(ctx, query, opts)
	default:
		return nil, fmt.Errorf("unsupported auth mode: %s", z.authMode)
	}
}

// searchWithAPIKey 使用 API Key 查询
func (z *ZoomEyeAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	maxAssets := opts.MaxAssets
	if maxAssets <= 0 {
		maxAssets = 100
	}
	if maxAssets > 10000 {
		maxAssets = 10000
	}

	var resp struct {
		Total   int `json:"total"`
		Matches []struct {
			Geoinfo struct {
				Country struct {
					Names struct {
						EN string `json:"en"`
						ZH string `json:"zh-CN"`
					} `json:"names"`
				} `json:"country"`
				City string  `json:"city"`
				Lon  float64 `json:"lon"`
				Lat  float64 `json:"lat"`
			} `json:"geoinfo"`
			IP       string `json:"ip"`
			Portinfo struct {
				Port     int      `json:"port"`
				Protocol string   `json:"protocol"`
				Service  string   `json:"service"`
				Banner   string   `json:"banner"`
				Title    string   `json:"title"`
				HTTP     string   `json:"http"`
				Hostname string   `json:"hostname"`
				Vuln     []string `json:"vuln"`
			} `json:"portinfo"`
			Timestamp string `json:"timestamp"`
		} `json:"matches"`
	}

	httpReq := z.client.R().
		SetContext(ctx).
		SetQueryParam("query", query).
		SetQueryParam("page", fmt.Sprintf("%d", opts.Page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", opts.PageSize)).
		SetQueryParam("type", "host").
		SetResult(&resp)

	httpResp, err := httpReq.Get(z.baseURL + "/host/search")
	if err != nil {
		return nil, fmt.Errorf("zoomeye api request failed: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("zoomeye api returned status %d", httpResp.StatusCode())
	}

	assets := z.parseResults(resp.Matches)

	return &SearchResult{
		Assets: assets,
		Total:  resp.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"zoomeye"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"zoomeye": float64(len(assets)) * z.meta.CostModel.CostPerAsset,
		},
	}, nil
}

// searchWithCookie 使用 Cookie 查询（网页版 API）
func (z *ZoomEyeAdapter) searchWithCookie(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	var resp struct {
		Total   int `json:"total"`
		Matches []struct {
			Geoinfo struct {
				Country struct {
					Names struct {
						EN string `json:"en"`
						ZH string `json:"zh-CN"`
					} `json:"names"`
				} `json:"country"`
				City string  `json:"city"`
				Lon  float64 `json:"lon"`
				Lat  float64 `json:"lat"`
			} `json:"geoinfo"`
			IP       string `json:"ip"`
			Portinfo struct {
				Port     int      `json:"port"`
				Protocol string   `json:"protocol"`
				Service  string   `json:"service"`
				Banner   string   `json:"banner"`
				Title    string   `json:"title"`
				HTTP     string   `json:"http"`
				Hostname string   `json:"hostname"`
				Vuln     []string `json:"vuln"`
			} `json:"portinfo"`
			Timestamp string `json:"timestamp"`
		} `json:"matches"`
	}

	httpReq := z.client.R().
		SetContext(ctx).
		SetQueryParam("query", query).
		SetQueryParam("page", fmt.Sprintf("%d", opts.Page)).
		SetQueryParam("page_size", fmt.Sprintf("%d", opts.PageSize)).
		SetQueryParam("type", "host").
		SetResult(&resp)

	// 网页版 API 端点
	httpResp, err := httpReq.Get(z.baseURL + "/search")
	if err != nil {
		return nil, fmt.Errorf("zoomeye web api request failed: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("zoomeye web api returned status %d", httpResp.StatusCode())
	}

	assets := z.parseResults(resp.Matches)

	return &SearchResult{
		Assets: assets,
		Total:  resp.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"zoomeye"},
			Channel:       "cookie",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"zoomeye": 0, // Cookie 模式不消耗配额
		},
	}, nil
}

// parseResults 解析结果
func (z *ZoomEyeAdapter) parseResults(matches []struct {
	Geoinfo struct {
		Country struct {
			Names struct {
				EN string `json:"en"`
				ZH string `json:"zh-CN"`
			} `json:"names"`
		} `json:"country"`
		City string  `json:"city"`
		Lon  float64 `json:"lon"`
		Lat  float64 `json:"lat"`
	} `json:"geoinfo"`
	IP       string `json:"ip"`
	Portinfo struct {
		Port     int      `json:"port"`
		Protocol string   `json:"protocol"`
		Service  string   `json:"service"`
		Banner   string   `json:"banner"`
		Title    string   `json:"title"`
		HTTP     string   `json:"http"`
		Hostname string   `json:"hostname"`
		Vuln     []string `json:"vuln"`
	} `json:"portinfo"`
	Timestamp string `json:"timestamp"`
}) []*model.Asset {
	assets := make([]*model.Asset, 0, len(matches))
	for _, r := range matches {
		asset := &model.Asset{
			ID:       fmt.Sprintf("zoomeye_%s_%d", r.IP, r.Portinfo.Port),
			IP:       r.IP,
			Port:     r.Portinfo.Port,
			Protocol: r.Portinfo.Protocol,
			Title:    r.Portinfo.Title,
			Server:   r.Portinfo.Service,
			Banner:   r.Portinfo.Banner,
			Host:     r.Portinfo.Hostname,
			Source:   "zoomeye",
			Sources:  []string{"zoomeye"},
			Extra: map[string]interface{}{
				"country":   r.Geoinfo.Country.Names.EN,
				"city":      r.Geoinfo.City,
				"lat":       r.Geoinfo.Lat,
				"lon":       r.Geoinfo.Lon,
				"vuln":      r.Portinfo.Vuln,
				"timestamp": r.Timestamp,
			},
		}
		assets = append(assets, asset)
	}
	return assets
}

func (z *ZoomEyeAdapter) GetSearchURL(query string) string {
	return fmt.Sprintf("https://www.zoomeye.org/searchResult?q=%s", query)
}

func (z *ZoomEyeAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !z.authed {
		return &QuotaStatus{
			Engine:          "zoomeye",
			HasAPIKey:       false,
			IsBrowserLogged: false,
		}, nil
	}

	// Cookie 模式不查询配额
	if z.authMode == AuthModeCookie {
		return &QuotaStatus{
			Engine:          "zoomeye",
			HasAPIKey:       false,
			IsBrowserLogged: true,
			LastCheckTime:   time.Now(),
		}, nil
	}

	resp, err := z.client.R().
		SetContext(ctx).
		Get(z.baseURL + "/resources-info")

	if err != nil {
		return nil, RedactedRequestError("zoomeye quota request failed", err)
	}
	if resp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("zoomeye quota api returned status %d", resp.StatusCode())
	}
	balance, err := parseZoomEyeQuota(resp.Body())
	if err != nil {
		return nil, err
	}

	return &QuotaStatus{
		Engine:          "zoomeye",
		HasAPIKey:       true,
		APIKeyBalance:   balance,
		IsBrowserLogged: false,
		LastCheckTime:   time.Now(),
	}, nil
}

func parseZoomEyeQuota(body []byte) (float64, error) {
	var resp struct {
		Code      int             `json:"code"`
		Message   string          `json:"message"`
		Plan      json.RawMessage `json:"plan"`
		Resources struct {
			Search int `json:"search"`
		} `json:"resources"`
		QuotaInfo struct {
			RemainTotalQuota int `json:"remain_total_quota"`
		} `json:"quota_info"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, fmt.Errorf("decode zoomeye quota response: %w", err)
	}
	if resp.Code != 0 && resp.Code != 60000 {
		return 0, fmt.Errorf("zoomeye quota api error %d: %s", resp.Code, SanitizeBody(resp.Message))
	}
	if len(resp.Plan) > 0 && resp.Plan[0] == '{' {
		var legacy struct {
			Resources int `json:"resources"`
		}
		if err := json.Unmarshal(resp.Plan, &legacy); err == nil && legacy.Resources != 0 {
			return float64(legacy.Resources), nil
		}
	}
	return float64(resp.QuotaInfo.RemainTotalQuota), nil
}

func (z *ZoomEyeAdapter) IsAuthenticated() bool {
	return z.authed
}

func (z *ZoomEyeAdapter) GetAuthMode() AuthMode {
	return z.authMode
}

// SetProxy configures an HTTP proxy for the ZoomEye adapter's client.
func (z *ZoomEyeAdapter) SetProxy(proxyURL string) {
	if proxyURL != "" {
		z.client.SetProxy(proxyURL)
	}
}
