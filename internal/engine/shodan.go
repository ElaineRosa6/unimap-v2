package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

type ShodanAdapter struct {
	baseAdapter
}

// shodanMatch 是 Shodan 搜索响应里的一条记录。Extra 收上游发来但下面没声明的
// 键——能力表把 http.favicon.hash 与 ssl.cert.fingerprint 列为可查字段
// （shodan.go:68），响应里也有它们，而闭结构体不声明时 encoding/json 直接静默
// 丢掉，correlationFingerprints 就一个指纹都取不到。
//
// 这个类型原来是在 Search 里写成的匿名结构。匿名结构没法挂 UnmarshalJSON，
// 也就没法把没声明的键收进来，所以必须先提成名类型。
type shodanMatch struct {
	IP        string   `json:"ip_str"`
	Port      int      `json:"port"`
	Transport string   `json:"transport"`
	Hostnames []string `json:"hostnames"`
	Domain    string   `json:"domain"`
	Title     string   `json:"title"`
	Server    string   `json:"server"`
	HTTP      struct {
		Title   string                     `json:"title"`
		Server  string                     `json:"server"`
		Status  int                        `json:"status_code"`
		Headers map[string]json.RawMessage `json:"headers"`
		HTML    string                     `json:"html"`
		Favicon struct {
			Hash json.RawMessage `json:"hash"`
		} `json:"favicon"`
	} `json:"http"`
	// SSL 用 json.RawMessage 而不是结构体：这里只需要 cert.fingerprint_sha256
	// 一个值，写成结构体就意味着 ssl 里其余键（subject / issuer / 有效期）
	// 全部被静默丢掉——那正是这一轮要修的那类 bug。原样留着，指纹另外提出来。
	SSL     json.RawMessage `json:"ssl"`
	Country string          `json:"country_code"`
	Region  string          `json:"region_code"`
	City    string          `json:"city"`
	ASN     string          `json:"asn"`
	Org     string          `json:"org"`
	ISP     string          `json:"isp"`
	OS      string          `json:"os"`
	Product string          `json:"product"`
	Version string          `json:"version"`
	Data    string          `json:"data"`

	Extra map[string]interface{} `json:"-"`
}

// UnmarshalJSON 把 shodanMatch 没声明的键收进 Extra，形状照 Quake 那一份：
// 类型别名绕过自身的 UnmarshalJSON，rawUnknown 按已知键名挑出其余键。
func (m *shodanMatch) UnmarshalJSON(data []byte) error {
	type alias shodanMatch
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*m = shodanMatch(aux)
	m.Extra = extra
	return nil
}

func NewShodanAdapter(apiKey string) *ShodanAdapter {
	return NewShodanAdapterWithBaseURL(apiKey, "https://api.shodan.io")
}

func NewShodanAdapterWithBaseURL(apiKey, baseURL string) *ShodanAdapter {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.shodan.io"
	}
	return &ShodanAdapter{
		baseAdapter: baseAdapter{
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
			baseURL: baseURL,
			client:  resty.New().SetTimeout(30 * time.Second),
			authed:  apiKey != "",
		},
	}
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
			Provenance:      syntaxProvenanceShodan,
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
		Get(s.baseURL + "/api-info")

	if err != nil {
		return SearchFailure("shodan", 0, "", RedactedRequestError("shodan auth check failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		// 认证检查失败也可能就是 401/403/5xx：把状态码带上，池子才知道
		// 这次是"这把 Key 不认"还是"上游现在不行"。
		return SearchFailure("shodan", httpResp.StatusCode(), "", nil)
	}

	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return SearchFailure("shodan", httpResp.StatusCode(), SanitizeBody(httpResp.String()), fmt.Errorf("shodan auth decode failed: %w", err))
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
		Matches []shodanMatch `json:"matches"`
		Total   int           `json:"total"`
		Error   string        `json:"error,omitempty"`
	}

	httpResp, err := s.client.R().
		SetContext(ctx).
		SetQueryParams(map[string]string{
			"key":   s.apiKey,
			"query": query,
			"page":  fmt.Sprintf("%d", page),
			"limit": fmt.Sprintf("%d", pageSize),
		}).
		Get(s.baseURL + "/shodan/host/search")

	if err != nil {
		return nil, SearchFailure("shodan", 0, "", RedactedRequestError("shodan api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("shodan", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return nil, SearchFailure("shodan", httpResp.StatusCode(), SanitizeBody(httpResp.String()), fmt.Errorf("shodan decode failed: %w", err))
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

		protocol := strings.ToLower(strings.TrimSpace(m.Transport))
		urlScheme := ""
		if m.HTTP.Status > 0 || m.HTTP.Title != "" || m.HTTP.Server != "" || m.HTTP.HTML != "" {
			if m.Port == 443 || m.Port == 8443 || (len(m.SSL) > 0 && string(m.SSL) != "null") {
				urlScheme = "https"
			} else {
				urlScheme = "http"
			}
		} else if protocol == "http" || protocol == "https" {
			urlScheme = protocol
		} else if protocol == "" {
			if m.Port == 443 || m.Port == 8443 {
				urlScheme = "https"
			} else {
				urlScheme = "http"
			}
			protocol = urlScheme
		}

		banner, bannerTruncated := truncateAssetBanner(m.Data)

		title := m.Title
		if title == "" {
			title = m.HTTP.Title
		}

		server := m.Server
		if server == "" {
			server = m.HTTP.Server
		}

		statusCode := m.HTTP.Status

		targetURL := ""
		if urlScheme != "" {
			targetHost := m.IP
			if host != "" {
				targetHost = host
			}
			if targetHost != "" {
				targetURL = fmt.Sprintf("%s://%s", urlScheme, net.JoinHostPort(targetHost, strconv.Itoa(m.Port)))
			}
		}

		header := shodanHeaderText(m.HTTP.Headers)

		extra := shodanExtra(m)
		if body, truncated := truncateAssetBody(m.HTTP.HTML); body != "" {
			extra["body"] = body
			if truncated {
				extra[ExtraBodyTruncatedKey] = true
			}
		}
		if banner != "" && bannerTruncated {
			extra[ExtraBannerTruncatedKey] = true
		}
		asset := &model.Asset{
			IP:         m.IP,
			Port:       m.Port,
			Protocol:   protocol,
			Host:       host,
			URL:        targetURL,
			Title:      title,
			Server:     server,
			Header:     header,
			StatusCode: statusCode,
			Banner:     banner,
			Source:     "shodan",
			Sources:    []string{"shodan"},
			Extra:      extra,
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

// shodanExtra 先写已知字段，再把上游没声明的键并进来，最后把两个嵌套指纹提成
// 扁平键。顺序不能反：同键时已知字段赢。
//
// favicon 与 ssl 都在嵌套层，rawUnknown 收到的是 map，而 fingerprintValue 明确
// 拒绝嵌套值，所以 http.favicon.hash 与 ssl.cert.fingerprint_sha256 必须显式
// 提出来。原始的 ssl 原样并进 Extra，提升不等于替换。
func shodanExtra(m shodanMatch) map[string]interface{} {
	extra := map[string]interface{}{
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
	}
	mergeExtraMissing(extra, m.Extra)
	if icon := fofaCellText(m.HTTP.Favicon.Hash); icon != "" {
		extra["favicon"] = icon
	}
	if len(m.SSL) > 0 && string(m.SSL) != "null" {
		// 落进 Extra 的形态要和 ZoomEye 那边一致：同一个 ssl 键在 ZoomEye 是解出来的
		// map、在 Shodan 是 json.RawMessage 的话，下游读 Extra 就得按引擎分支处理，
		// 而 Extra 本来就是给下游统一读的。结构体里留 RawMessage 是为了"别丢键"，
		// 这里解成 map 是为了"形态统一"，两件事不冲突。
		var ssl map[string]interface{}
		if err := json.Unmarshal(m.SSL, &ssl); err == nil && len(ssl) > 0 {
			extra["ssl"] = ssl
		} else {
			// 解不成对象（上游发了数组或畸形值）就原样留着：丢键比形态不一致更糟。
			extra["ssl"] = m.SSL
		}
		if cert := shodanCertFingerprint(m.SSL); cert != "" {
			extra["cert"] = cert
		}
	}
	return extra
}

// shodanCertFingerprint 从 ssl 里取出证书指纹。只取这一个值，其余键靠原样
// 保留的 ssl 兜底；取不到就返回空——取不到就是没有，不猜。
func shodanCertFingerprint(raw json.RawMessage) string {
	var ssl struct {
		Cert struct {
			Fingerprint string `json:"fingerprint_sha256"`
		} `json:"cert"`
	}
	if json.Unmarshal(raw, &ssl) != nil {
		return ""
	}
	return strings.TrimSpace(ssl.Cert.Fingerprint)
}

func (s *ShodanAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !s.authed {
		return &QuotaStatus{
			Engine:    "shodan",
			HasAPIKey: false,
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
		Get(s.baseURL + "/api-info")

	if err != nil {
		return nil, SearchFailure("shodan", 0, "", RedactedRequestError("shodan quota request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		// 过去这里返回零余额且不带 error，调用方会把"配额接口挂了"读成
		// "余额为 0 已耗尽"。查不到就是查不到，直接用 error 表示未知。
		return nil, SearchFailure("shodan", httpResp.StatusCode(), "", nil)
	}

	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return nil, SearchFailure("shodan", httpResp.StatusCode(), SanitizeBody(httpResp.String()), fmt.Errorf("shodan quota decode failed: %w", err))
	}

	return &QuotaStatus{
		Engine:        "shodan",
		HasAPIKey:     true,
		APIKeyBalance: float64(resp.Credits),
		BalanceKnown:  true,
		LastCheckTime: time.Now(),
	}, nil
}

// shodanHeaderText 把 Shodan 的 http.headers 摊成一段 "Name: value" 文本。
//
// 值用 json.RawMessage 收而不是 string：Shodan 对重复出现的头（Set-Cookie 是
// 最常见的一个）返回的是字符串数组，写死 map[string]string 会让那种响应的**整条**
// 解析失败——那是一次"搜索失败"，不是"这个目标没有响应头"。v1 适配器对整个
// http 对象用 map[string]interface{} 并注释"keeps every sub-key instead of
// failing to decode numeric values into string fields"，防的是同一类坑。
//
// 顺序不保证：map 遍历本身无序，而调用方只把这段文本当展示用，不当结构化数据。
func shodanHeaderText(headers map[string]json.RawMessage) string {
	if len(headers) == 0 {
		return ""
	}
	var text strings.Builder
	for name, raw := range headers {
		text.WriteString(name)
		text.WriteString(": ")
		text.WriteString(shodanHeaderValues(raw))
		text.WriteString("\n")
	}
	return text.String()
}

// shodanHeaderValues 接受单个字符串或字符串数组两种形状，数组用 ", " 连起来。
func shodanHeaderValues(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single
	}
	var repeated []string
	if json.Unmarshal(raw, &repeated) == nil {
		return strings.Join(repeated, ", ")
	}
	// 数字或别处的标量也照原样带上，总比丢掉强。
	return strings.Trim(string(raw), `"`)
}
