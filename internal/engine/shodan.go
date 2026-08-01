package engine

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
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
			QuerySyntax: `Supports: ip, port, hostname, os, org, isp, country, city, net, product, version, vuln, http.title, http.html, http.server, ssl, etc.
Examples: port:80, country:CN, hostname:example.com, http.title:"login", product:nginx`,
			RateLimit: RateLimitConfig{
				QPS:              1,
				RequestsPerMinute: 5,
				RequestsPerDay:   100,
			},
			CostModel: CostModel{
				CostPerQuery:  1.0,
				CostPerAsset:  0.01,
				FreeQuota:     100,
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

func (s *ShodanAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name: "Shodan",
		QuerySyntax: QuerySyntaxInfo{
			Operators:      `ip, port, hostname, os, org, isp, country, city, net, product, version, vuln, http.title, http.html, http.server, http.status, ssl, before, after`,
			FieldFormat:    `filter:value`,
			ExampleSimple:  `port:80`,
			ExampleCombined: `port:80 country:US http.title:"login"`,
			Notes:          "Shodan uses filter:value syntax, supports logical operators (AND implicit, OR), negation (-), wildcards (*)",
		},
		SupportedFields: []string{"ip", "port", "hostname", "os", "org", "isp", "country", "city", "net", "product", "version", "vuln", "http.title", "http.html", "http.server", "http.status", "ssl.cert.subject", "ssl.cert.issuer"},
		Strengths:      []string{"Comprehensive port scanning data", "Service fingerprinting", "Vulnerability detection (vuln filter)", "SSL certificate search", "Internet-wide scanning"},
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
		return RedactedRequestError("shodan auth check failed", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return ErrAuthenticationFailed
	}

	s.authed = true
	return nil
}

func (s *ShodanAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !s.authed {
		return nil, ErrAuthenticationFailed
	}

	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 1000 {
		pageSize = 1000
	}

	page := opts.Page
	if page <= 0 {
		page = 1
	}

	var resp struct {
		Matches []struct {
			IP        string            `json:"ip_str"`
			Port      int               `json:"port"`
			Transport string            `json:"transport"`
			Hostnames []string          `json:"hostnames"`
			Domain    string            `json:"domain"`
			Title     string            `json:"title"`
			Server    string            `json:"server"`
			HTTP      struct {
				Title  string            `json:"title"`
				Server string            `json:"server"`
				Status int               `json:"status"`
				Headers map[string]string `json:"headers"`
				HTML   string            `json:"html"`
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
		return nil, RedactedRequestError("shodan api request failed", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, fmt.Errorf("shodan api returned status %d", httpResp.StatusCode())
	}

	if resp.Error != "" {
		return nil, fmt.Errorf("shodan api error: %s", resp.Error)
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
				"country":      m.Country,
				"region":       m.Region,
				"city":         m.City,
				"asn":          m.ASN,
				"org":          m.Org,
				"isp":          m.ISP,
				"os":           m.OS,
				"product":      m.Product,
				"version":      m.Version,
				"hostnames":    m.Hostnames,
			},
		}

		assets = append(assets, asset)
	}

	return &SearchResult{
		Assets: assets,
		Total:  resp.Total,
		Stats: &SearchStats{
			EnginesUsed:   []string{"shodan"},
			Channel:      "api",
			ExecutionTime: httpResp.Time(),
		},
		QuotaUsed: map[string]float64{
			"shodan": s.meta.CostModel.CostPerQuery + float64(len(assets))*s.meta.CostModel.CostPerAsset,
		},
	}, nil
}

func (s *ShodanAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !s.authed {
		return &QuotaStatus{
			Engine:      "shodan",
			HasAPIKey:   false,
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
		return nil, RedactedRequestError("shodan quota request failed", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return &QuotaStatus{
			Engine:      "shodan",
			HasAPIKey:   true,
			IsBrowserLogged: false,
		}, nil
	}

	return &QuotaStatus{
		Engine:        "shodan",
		HasAPIKey:     true,
		APIKeyBalance: float64(resp.Credits),
		IsBrowserLogged: false,
		LastCheckTime: time.Now(),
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