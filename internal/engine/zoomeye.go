package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// ZoomEyeAdapter is the ZoomEye engine adapter for v2.0
type ZoomEyeAdapter struct {
	baseAdapter
}

type zoomEyeV2Item struct {
	IP           string          `json:"ip"`
	Port         json.RawMessage `json:"port"`
	Service      string          `json:"service"`
	Banner       string          `json:"banner"`
	Title        string          `json:"title"`
	Server       string          `json:"server"`
	Hostname     string          `json:"hostname"`
	Domain       string          `json:"domain"`
	Country      string          `json:"country"`
	CountryName  string          `json:"country.name"`
	CountryCode  string          `json:"country.code"`
	ProvinceName string          `json:"province.name"`
	City         string          `json:"city"`
	CityName     string          `json:"city.name"`
	Org          string          `json:"org"`
	OrgName      string          `json:"organization.name"`
	ISP          string          `json:"isp"`
	ISPName      string          `json:"isp.name"`
	LastSeen     string          `json:"last_seen"`
	URL          string          `json:"url"`
	PortInfo     map[string]any  `json:"portinfo"`
	// Extra 收上游发来但上面没声明的键。ZoomEye 的能力表把 iconhash 与
	// ssl.cert.fingerprint 列为可查字段（zoomeye.go:97），响应里也有它们，
	// 而闭结构体不声明时 encoding/json 直接静默丢掉——correlationFingerprints
	// 正是从 asset.Extra 里按 icon / cert 键名取指纹的。
	Extra map[string]interface{} `json:"-"`
}

// UnmarshalJSON 把 zoomEyeV2Item 没声明的键收进 Extra，形状照 Quake 那一份：
// 类型别名绕过自身的 UnmarshalJSON，rawUnknown 按已知键名挑出其余键。
func (i *zoomEyeV2Item) UnmarshalJSON(data []byte) error {
	type alias zoomEyeV2Item
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*i = zoomEyeV2Item(aux)
	i.Extra = extra
	return nil
}

// NewZoomEyeAdapter creates a new ZoomEye adapter
func NewZoomEyeAdapter(apiKey string) *ZoomEyeAdapter {
	return NewZoomEyeAdapterWithBaseURL(apiKey, "https://api.zoomeye.org")
}

// NewZoomEyeAdapterWithBaseURL creates a new ZoomEye adapter with an optional base URL override.
func NewZoomEyeAdapterWithBaseURL(apiKey, baseURL string) *ZoomEyeAdapter {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.zoomeye.org"
	}
	return &ZoomEyeAdapter{
		baseAdapter: baseAdapter{
			meta: EngineMeta{
				Name:       "zoomeye",
				Type:       EngineTypeBoth,
				AuthMethod: AuthMethodAPIKey,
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
			baseURL: baseURL,
			client: resty.New().
				SetTimeout(30*time.Second).
				SetHeader("API-KEY", apiKey),
			authed: apiKey != "",
		},
	}
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《ZoomEye查询语法及API文档》写成；官方平台语法会变，改这里之前先复核该文档。
func (z *ZoomEyeAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name:           "ZoomEye",
		PrecisionTiers: precisionTiers("zoomeye"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `= (包含)  == (精确且区分大小写)  != (排除)  && (AND)  || (OR)  () (分组)  * (通配)`,
			FieldFormat:     `field="value"`,
			Quoting:         `字符串加双引号（单引号也行）：title="knownsec"；country="CN" 这类代码值同样加引号`,
			ExampleSimple:   `title="knownsec"`,
			ExampleCombined: `service="ssh" && country="CN" && port=80`,
			ExampleComplex:  `(port=80 || port=443) && country="JP" && subdivisions!="beijing"`,
			Notes:           `ZoomEye 自己的 API 换过写法：早期的 v1 接口用 +field:"value" 冒号写法加 +/- 前缀，现在的 v2 接口统一成 field="value" 加 && / || / !=，本适配器走后者。= 是包含匹配，== 才严格精确且区分大小写，* 是模糊通配（title="google*"）。字段名用 ZoomEye v2 的原生名：subdivisions 是省/州（不是 region），organization 是 org 的别名，http.header.server / http.header.status_code 而不是 server / status_code，hostname 而不是 host，cidr="52.2.254.36/24" 查网段，ip= 支持 IPv6，icp.number / icp.name 查备案，ssl.cert.* 查证书。after= / before= 必须和其他条件一起用。`,
			Provenance:      syntaxProvenanceZoomEye,
		},
		SupportedFields: []string{"ip", "cidr", "port", "hostname", "domain", "org", "organization", "isp", "asn", "country", "subdivisions", "city", "title", "banner", "http.header", "http.header.server", "http.header.version", "http.header.status_code", "http.body", "http.body_hash", "app", "service", "device", "os", "product", "protocol", "industry", "is_honeypot", "icp.number", "icp.name", "ssl.cert.subject.cn", "ssl.cert.issuer.cn", "ssl.cert.fingerprint", "iconhash", "filehash", "after", "before"},
		Strengths:       []string{"漏洞数据关联", "Web应用指纹", "IoT设备搜索", "历史数据查询"},
		RateLimit:       z.meta.RateLimit,
		CostModel:       z.meta.CostModel,
	}
}

func (z *ZoomEyeAdapter) Authenticate(ctx context.Context) error {
	// 只有 API Key 一种凭据来源：Cookie/浏览器登录态通道不在这台引擎上提供。
	if z.apiKey == "" {
		return ErrAuthenticationFailed
	}
	z.authed = true
	return nil
}

func (z *ZoomEyeAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !z.authed {
		return nil, ErrAuthenticationFailed
	}

	return z.searchWithAPIKey(ctx, query, opts)
}

// searchWithAPIKey 使用 API Key 查询
func (z *ZoomEyeAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	// pagesize 是上游页宽，只能来自 PageSize；过去这里用 MaxAssets，导致
	// 同一个请求在 ZoomEye 与 FOFA/Hunter 上抓的条数不同。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	var resp struct {
		Code    int             `json:"code"`
		Error   string          `json:"error"`
		Message string          `json:"message"`
		Total   int             `json:"total"`
		Data    []zoomEyeV2Item `json:"data"`
	}

	httpReq := z.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetBody(map[string]any{
			"qbase64":  base64.RawURLEncoding.EncodeToString([]byte(query)),
			"page":     page,
			"pagesize": pageSize,
		})

	httpResp, err := httpReq.Post(z.baseURL + "/v2/search")
	if err != nil {
		return nil, SearchFailure("zoomeye", 0, "", RedactedRequestError("zoomeye api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("zoomeye", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}
	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return nil, SearchFailure("zoomeye", httpResp.StatusCode(), SanitizeBody(httpResp.String()), fmt.Errorf("zoomeye decode failed: %w", err))
	}
	if resp.Code != 60000 {
		return nil, SearchFailure("zoomeye", statusFromCode(resp.Code),
			fmt.Sprintf("code %d (%s): %s", resp.Code, resp.Error, SanitizeBody(resp.Message)), nil)
	}

	assets := parseZoomEyeV2Results(resp.Data)

	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               page,
			PageSize:           pageSize,
			UpstreamTotal:      resp.Total,
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{
			EnginesUsed:   []string{"zoomeye"},
			Channel:       "api",
			ExecutionTime: httpResp.Time(),
		},
	}
	result.FinishPagination()
	return result, nil
}

func parseZoomEyeV2Results(items []zoomEyeV2Item) []*model.Asset {
	assets := make([]*model.Asset, 0, len(items))
	for _, item := range items {
		if item.IP == "" && item.URL == "" && item.Hostname == "" && item.Domain == "" {
			continue
		}
		port := zoomEyePort(item.Port, item.PortInfo)
		service := item.Service
		if service == "" {
			service, _ = item.PortInfo["service"].(string)
		}
		if service == "" {
			service, _ = item.PortInfo["protocol"].(string)
		}
		title := item.Title
		if title == "" {
			title, _ = item.PortInfo["title"].(string)
		}
		banner := item.Banner
		if banner == "" {
			banner, _ = item.PortInfo["banner"].(string)
		}
		country := item.CountryCode
		if country == "" {
			country = item.CountryName
		}
		if country == "" {
			country = item.Country
		}
		org := item.OrgName
		if org == "" {
			org = item.Org
		}
		isp := item.ISPName
		if isp == "" {
			isp = item.ISP
		}
		extra := zoomEyeExtra(item, country, org, isp)
		if body, truncated := truncateAssetBody(zoomEyeBody(item.PortInfo)); body != "" {
			extra["body"] = body
			if truncated {
				extra[ExtraBodyTruncatedKey] = true
			}
		}
		cutBanner, bannerTruncated := truncateAssetBanner(banner)
		if cutBanner != "" && bannerTruncated {
			extra[ExtraBannerTruncatedKey] = true
		}
		assets = append(assets, &model.Asset{
			ID:       fmt.Sprintf("zoomeye_%s_%d", item.IP, port),
			IP:       item.IP,
			Port:     port,
			Protocol: service,
			Host:     firstNonEmpty(item.Hostname, item.Domain),
			URL:      item.URL,
			Title:    title,
			Server:   item.Server,
			Banner:   cutBanner,
			Source:   "zoomeye",
			Sources:  []string{"zoomeye"},
			Extra:    extra,
		})
	}
	return assets
}

// zoomEyeBody 优先取 portinfo.http.body：它是 HTTP 层按响应体单独给出的字段。
// 老响应可能只有 portinfo.body，但后者有时混着响应头或抓包文本，所以只作后备。
func zoomEyeBody(portInfo map[string]any) string {
	if httpInfo, ok := portInfo["http"].(map[string]any); ok {
		if body, ok := httpInfo["body"].(string); ok && strings.TrimSpace(body) != "" {
			return body
		}
	}
	body, _ := portInfo["body"].(string)
	return body
}

// zoomEyeExtra 先写已知字段，再把上游没声明的键并进来，最后把嵌套里的证书指纹
// 提成扁平键。顺序不能反：同键时已知字段赢。
//
// iconhash 是顶层标量，rawUnknown 直接就能收到；ssl 是嵌套对象，收到的是 map，
// 而 fingerprintValue 明确拒绝嵌套值，所以 ssl.cert.fingerprint 必须显式提出来。
func zoomEyeExtra(item zoomEyeV2Item, country, org, isp string) map[string]interface{} {
	extra := map[string]interface{}{
		"domain":    item.Domain,
		"country":   country,
		"province":  item.ProvinceName,
		"city":      firstNonEmpty(item.CityName, item.City),
		"org":       org,
		"isp":       isp,
		"last_seen": item.LastSeen,
	}
	mergeExtraMissing(extra, item.Extra)
	if cert := zoomEyeCertFingerprint(item.Extra); cert != "" {
		extra["cert"] = cert
	}
	return extra
}

// zoomEyeCertFingerprint 从嵌套的 ssl 对象里取出证书指纹。上游没声明 ssl 的
// 形状，所以按 map 逐层找，找不到就返回空——取不到就是没有，不猜。
func zoomEyeCertFingerprint(raw map[string]interface{}) string {
	ssl, ok := raw["ssl"].(map[string]interface{})
	if !ok {
		return ""
	}
	cert, ok := ssl["cert"].(map[string]interface{})
	if !ok {
		return ""
	}
	return scalarText(cert["fingerprint"])
}

// scalarText 把上游解出来的值转成文本：标量按原样，其余（map、slice、nil）
// 返回空字符串。调用方用它判断"这一位上到底有没有值"。
func scalarText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return ""
	}
}

func zoomEyePort(raw json.RawMessage, portInfo map[string]any) int {
	var port int
	if len(raw) > 0 && json.Unmarshal(raw, &port) == nil {
		return port
	}
	var text string
	if len(raw) > 0 && json.Unmarshal(raw, &text) == nil {
		port, _ = strconv.Atoi(text)
		return port
	}
	if value, ok := portInfo["port"].(float64); ok {
		return int(value)
	}
	if value, ok := portInfo["port"].(string); ok {
		port, _ = strconv.Atoi(value)
	}
	return port
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (z *ZoomEyeAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !z.authed {
		return &QuotaStatus{
			Engine:    "zoomeye",
			HasAPIKey: false,
		}, nil
	}

	resp, err := z.client.R().
		SetContext(ctx).
		Get(z.baseURL + "/resources-info")

	if err != nil {
		return nil, SearchFailure("zoomeye", 0, "", RedactedRequestError("zoomeye quota request failed", err))
	}
	if resp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("zoomeye", resp.StatusCode(), SanitizeBody(string(resp.Body())), nil)
	}
	balance, err := parseZoomEyeQuota(resp.Body())
	if err != nil {
		return nil, err
	}

	return &QuotaStatus{
		Engine:        "zoomeye",
		HasAPIKey:     true,
		APIKeyBalance: balance,
		BalanceKnown:  true,
		LastCheckTime: time.Now(),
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
		QuotaInfo *struct {
			RemainTotalQuota int `json:"remain_total_quota"`
		} `json:"quota_info"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, fmt.Errorf("decode zoomeye quota response: %w", err)
	}
	if resp.Code != 0 && resp.Code != 60000 {
		return 0, SearchFailure("zoomeye", statusFromCode(resp.Code), SanitizeBody(resp.Message), nil)
	}
	if len(resp.Plan) > 0 && resp.Plan[0] == '{' {
		var legacy struct {
			Resources int `json:"resources"`
		}
		if err := json.Unmarshal(resp.Plan, &legacy); err == nil && legacy.Resources != 0 {
			return float64(legacy.Resources), nil
		}
	}
	if resp.QuotaInfo != nil {
		return float64(resp.QuotaInfo.RemainTotalQuota), nil
	}
	return float64(resp.Resources.Search), nil
}
