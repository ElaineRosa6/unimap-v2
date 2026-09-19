package engine

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

type ShodanAdapter struct {
	meta    EngineMeta
	apiKey  string
	baseURL string
	client  *resty.Client
	authed  bool
}

func NewShodanAdapter(apiKey string) *ShodanAdapter {
	return &ShodanAdapter{
		meta: EngineMeta{
			Name:       "shodan",
			Type:       EngineTypeAPI,
			AuthMethod: AuthMethodAPIKey,
			RateLimit: RateLimitConfig{
				QPS:               1,
				RequestsPerMinute: 5,
				RequestsPerDay:    100,
			},
			CostModel: CostModel{
				CostPerQuery: 1.0,
				CostPerAsset: 0.01,
				FreeQuota:    100,
			},
			Enabled: true,
		},
		apiKey:  apiKey,
		baseURL: "https://api.shodan.io",
		client:  resty.New().SetTimeout(30 * time.Second),
		authed:  apiKey != "",
	}
}

func (s *ShodanAdapter) Meta() EngineMeta {
	return s.meta
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《Shodan查询语法及API文档》写成；官方平台语法会变，改这里之前先复核该文档。
func (s *ShodanAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name:           "Shodan",
		PrecisionTiers: precisionTiers("shodan"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `: (过滤器)  空格 (AND)  同字段逗号 (OR：port:80,443)  -filter:value (NOT)`,
			FieldFormat:     `filter:value`,
			Quoting:         `值不含空格可以不加引号；含空格必须加：org:"Amazon.com, Inc."`,
			ExampleSimple:   `http.title:"Example"`,
			ExampleCombined: `product:nginx country:JP port:443`,
			ExampleComplex:  `net:203.0.113.0/24 port:443 after:2026-01-01`,
			Notes:           `没有 && / || 也没有括号：多个过滤器用空格并列就是 AND，取反写 -filter:value。同一字段的"或"只能写成 port:80,443；跨字段 OR 无解，请拆成多条查询。不带过滤器的裸词搜的是 Banner 正文（nginx country:JP）。net: 收 CIDR，asn:AS13335 要带 AS 前缀，vuln:CVE-2026-1234 查漏洞，before: / after: 限定日期。完整过滤器列表以引擎 search/filters 接口为准。`,
		},
		SupportedFields: []string{"ip", "net", "port", "transport", "country", "city", "region", "org", "isp", "asn", "hostname", "domain", "os", "product", "version", "cpe", "http.title", "http.html", "http.server", "http.status", "http.favicon.hash", "ssl.cert.subject.cn", "ssl.cert.issuer.cn", "ssl.cert.fingerprint", "vuln", "tag", "before", "after"},
		Strengths:       []string{"Comprehensive port scanning data", "Service fingerprinting", "Vulnerability detection (vuln filter)", "SSL certificate search", "Internet-wide scanning"},
		RateLimit:       s.meta.RateLimit,
		CostModel:       s.meta.CostModel,
	}
}

func (s *ShodanAdapter) Authenticate(ctx context.Context) error {
	if s.apiKey == "" {
		return ErrAuthenticationFailed
	}

	var resp struct {
		Plan     string `json:"plan"`
		Credits  int    `json:"query_credits"`
		Unlocked bool   `json:"unlocked"`
	}

	httpResp, err := s.client.R().
		SetContext(ctx).
		SetQueryParam("key", s.apiKey).
		SetResult(&resp).
		Get(s.baseURL + "/api-info")

	if err != nil {
		return SearchFailure("shodan", 0, "", RedactedRequestError("shodan auth check failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		// 认证检查失败也可能就是 401/403/5xx：把状态码带上，池子才知道
		// 这次是"这把 Key 不认"还是"上游现在不行"。
		return SearchFailure("shodan", httpResp.StatusCode(), "", nil)
	}

	s.authed = true
	return nil
}

func (s *ShodanAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !s.authed {
		return nil, ErrAuthenticationFailed
	}

	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 1000)

	var resp struct {
		Matches []struct {
			IP        string   `json:"ip_str"`
			Port      int      `json:"port"`
			Transport string   `json:"transport"`
			Hostnames []string `json:"hostnames"`
			Domain    string   `json:"domain"`
			Title     string   `json:"title"`
			Server    string   `json:"server"`
			HTTP      struct {
				Title   string            `json:"title"`
				Server  string            `json:"server"`
				Status  int               `json:"status"`
				Headers map[string]string `json:"headers"`
				HTML    string            `json:"html"`
			} `json:"http"`
			Country string `json:"country_code"`
			Region  string `json:"region_code"`
			City    string `json:"city"`
			ASN     string `json:"asn"`
			Org     string `json:"org"`
			ISP     string `json:"isp"`
			OS      string `json:"os"`
			Product string `json:"product"`
			Version string `json:"version"`
			Data    string `json:"data"`
		} `json:"matches"`
		Total int    `json:"total"`
		Error string `json:"error,omitempty"`
	}

	httpResp, err := s.client.R().
		SetContext(ctx).
		SetQueryParams(map[string]string{
			"key":   s.apiKey,
			"query": query,
			"page":  fmt.Sprintf("%d", page),
			"limit": fmt.Sprintf("%d", pageSize),
		}).
		SetResult(&resp).
		Get(s.baseURL + "/shodan/host/search")

	if err != nil {
		return nil, SearchFailure("shodan", 0, "", RedactedRequestError("shodan api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("shodan", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if resp.Error != "" {
		return nil, BusinessFailure("shodan", resp.Error)
	}

	assets := make([]*model.Asset, 0, len(resp.Matches))
	for _, m := range resp.Matches {
		host := m.Domain
		if host == "" && len(m.Hostnames) > 0 {
			host = m.Hostnames[0]
		}

		protocol := m.Transport
		if protocol == "" {
			if m.Port == 443 {
				protocol = "https"
			} else {
				protocol = "http"
			}
		}

		banner := m.Data
		if len(banner) > 500 {
			banner = banner[:500]
		}

		title := m.Title
		if title == "" {
			title = m.HTTP.Title
		}

		server := m.Server
		if server == "" {
			server = m.HTTP.Server
		}

		statusCode := m.HTTP.Status

		url := fmt.Sprintf("%s://%s:%d", protocol, m.IP, m.Port)
		if host != "" {
			url = fmt.Sprintf("%s://%s:%d", protocol, host, m.Port)
		}

		header := ""
		if m.HTTP.Headers != nil {
			for k, v := range m.HTTP.Headers {
				header += k + ": " + v + "\n"
			}
		}

		asset := &model.Asset{
			IP:         m.IP,
			Port:       m.Port,
			Protocol:   protocol,
			Host:       host,
			URL:        url,
			Title:      title,
			Server:     server,
			Header:     header,
			StatusCode: statusCode,
			Banner:     banner,
			Source:     "shodan",
			Sources:    []string{"shodan"},
			Extra: map[string]interface{}{
				"country":   m.Country,
				"region":    m.Region,
				"city":      m.City,
				"asn":       m.ASN,
				"org":       m.Org,
				"isp":       m.ISP,
				"os":        m.OS,
				"product":   m.Product,
				"version":   m.Version,
				"hostnames": m.Hostnames,
			},
		}

		assets = append(assets, asset)
	}

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"shodan"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
	}
	result.FinishPagination()
	return result, nil
}

func (s *ShodanAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !s.authed {
		return &QuotaStatus{
			Engine:          "shodan",
			HasAPIKey:       false,
			IsBrowserLogged: false,
		}, nil
	}

	var resp struct {
		Plan         string `json:"plan"`
		Credits      int    `json:"query_credits"`
		ScanCredits  int    `json:"scan_credits"`
		MonitoredIPs int    `json:"monitored_ips"`
		Unlocked     bool   `json:"unlocked"`
	}

	httpResp, err := s.client.R().
		SetContext(ctx).
		SetQueryParam("key", s.apiKey).
		SetResult(&resp).
		Get(s.baseURL + "/api-info")

	if err != nil {
		return nil, SearchFailure("shodan", 0, "", RedactedRequestError("shodan quota request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		// 过去这里返回零余额且不带 error，调用方会把"配额接口挂了"读成
		// "余额为 0 已耗尽"。查不到就是查不到，直接用 error 表示未知。
		return nil, SearchFailure("shodan", httpResp.StatusCode(), "", nil)
	}

	return &QuotaStatus{
		Engine:          "shodan",
		HasAPIKey:       true,
		APIKeyBalance:   float64(resp.Credits),
		BalanceKnown:    true,
		IsBrowserLogged: false,
		LastCheckTime:   time.Now(),
	}, nil
}

func (s *ShodanAdapter) IsAuthenticated() bool {
	return s.authed
}

// SetProxy configures an HTTP proxy for the Shodan adapter's client.
func (s *ShodanAdapter) SetProxy(proxyURL string) {
	if proxyURL != "" {
		s.client.SetProxy(proxyURL)
	}
}
