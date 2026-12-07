package engine

import (
	"context"
	"encoding/json"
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
	baseAdapter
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
	return NewQuakeAdapterWithBaseURL(apiKey, "https://quake.360.net/api")
}

// NewQuakeAdapterWithBaseURL creates a new Quake adapter with an optional base URL override.
func NewQuakeAdapterWithBaseURL(apiKey, baseURL string) *QuakeAdapter {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://quake.360.net/api"
	}
	return &QuakeAdapter{
		baseAdapter: baseAdapter{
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
			baseURL: baseURL,
			client: resty.New().
				SetTimeout(30*time.Second).
				SetHeader("X-QuakeToken", apiKey),
			authed: apiKey != "",
		},
	}
}

// Capabilities 返回该引擎的能力与语法速查表。语法部分 2026-10-12 用真实 Key 逐条
// 回跑过，改这里之前先复核当时的实测记录：文档里有两处说法与上游实际行为相反，
// 已经按实测改写，别再照旧文档改回去。
func (q *QuakeAdapter) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		Name:           "360 Quake",
		PrecisionTiers: precisionTiers("quake"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `: (匹配)  AND / OR / NOT  && / || / !=  (小写 and / or / not 同样认)  () (分组)  [N TO M] (区间)`,
			FieldFormat:     `field:value`,
			Quoting:         `文本值加双引号：app:"Apache"。数值加不加引号结果完全一致（实测 port:"443" 与 port:443 命中同一批 1252479557 条），不必纠结。`,
			ExampleSimple:   `app:"Apache"`,
			ExampleCombined: `country_cn:"中国" AND NOT province_cn:"台湾省" && app:"Apache"`,
			ExampleComplex:  `(port:443 || port:8443) && domain:"*.example.com" && os:"Linux"`,
			Notes:           `分隔符是冒号不是等号。2026-10-12 实测纠正了旧文档的两处说法：① 旧文档写"不认 && 和 ||"，实际上 && 就是 AND、|| 就是 OR（app:"Apache" AND port:443 与 app:"Apache" && port:443 同为 131600841 条），四种写法都可以用；② 旧文档写 port:"443" 会被拒，实际上引号不影响数值字段。真正要注意的是第三个坑：用等号写 app="Apache" 不报错，但一条都不返回（total=0）——空结果不是"没有资产"，是写法不被当成匹配。country_cn / province_cn / city_cn 收中文名，country: 收国家代码；response:"keyword" 搜响应正文；domain:"*.example.com" 支持通配；ip:"1.1.1.1/22" 支持 CIDR；port:[50 TO 60] 是端口区间，四种写法实测均被接受。`,
			Provenance:      syntaxProvenanceQuake,
		},
		SupportedFields: []string{"ip", "port", "transport", "hostname", "domain", "service", "app", "response", "os", "title", "headers", "server", "status_code", "cert", "country", "country_cn", "province", "province_cn", "city", "city_cn", "asn", "org", "isp", "is_ipv6", "icp_nature"},
		Strengths:       []string{"强大的服务识别能力", "丰富的协议支持", "位置信息精确"},
		RateLimit:       q.meta.RateLimit,
		CostModel:       q.meta.CostModel,
	}
}

func (q *QuakeAdapter) Authenticate(ctx context.Context) error {
	// 只有 API Key 一种凭据来源：Cookie/浏览器登录态通道不在这台引擎上提供。
	if q.apiKey == "" {
		return ErrAuthenticationFailed
	}
	q.authed = true
	return nil
}

func (q *QuakeAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !q.authed {
		return nil, ErrAuthenticationFailed
	}

	return q.searchWithAPIKey(ctx, query, opts)
}

// searchWithAPIKey 使用 API Key 查询
func (q *QuakeAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	// start/size 描述的是上游翻页位置与页宽。过去这里用 MaxAssets 当 size，
	// 而 FOFA/Hunter 用 PageSize，同一个请求在不同引擎上抓的条数不一样。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	// 请求体只有 query / start / size，和 v1 的 quakeSearchRequest 一致——不发
	// include。
	//
	// 这里曾经发一份 include 白名单，2026-10-12 实测发现它按「可筛选字段」校验，
	// 传了不认识的字段整条请求以 code q2001 失败（当时带着 "location"，于是每一次
	// Quake 搜索都必然失败）。修掉那个之后白名单留了下来，但它是个**过滤器**：
	// 上游只返回点过名的字段，于是 domain / url / location.* / service.http.status_code
	// 这些 v1 能拿到的字段被我们自己挡在门外，而且不报错。
	//
	// 把缺的字段补进 include 不是出路：实测的合法集合里本来就没有它们（location
	// 就是因为不在集合里才触发 q2001 的），补进去等于把 100% 失败改回来。所以
	// 照 v1 的做法整个不发，让上游按默认集合返回，解析层再用 Extra 把没声明的
	// 键全收住。真要是上游哪天要求必须带 include，q2001 会带着它的原文报出来，
	// 不会是安静丢字段。
	searchReq := map[string]interface{}{
		"query":        query,
		"start":        (page - 1) * pageSize,
		"size":         pageSize,
		"ignore_cache": false,
	}

	var resp struct {
		Code    any             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
		Meta    struct {
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
			Quota struct {
				Remain int `json:"remain"`
			} `json:"quota"`
		} `json:"meta"`
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		SetBody(searchReq).
		Post(q.baseURL + "/v3/search/quake_service")

	if err != nil {
		return nil, SearchFailure("quake", 0, "", RedactedRequestError("quake api request failed", err))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("quake", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return nil, SearchFailure("quake", httpResp.StatusCode(), "quake returned non-JSON response: "+SanitizeBody(httpResp.String()), err)
	}

	if !quakeSuccessCode(resp.Code) {
		return nil, SearchFailure("quake", quakeErrorStatus(resp.Code), resp.Message, nil)
	}

	// data 延迟到 code 检查之后才解析。上游报错时 data 是 {}（对象不是数组），
	// 边收边解析会让 resty 抛一个 "cannot unmarshal object into ..." 的 Go 报错，
	// 把上游真正的说明（"筛选字段传参错误: [...]"）整个盖掉——调用方看到的是
	// 我们的解析 bug，而不是它该改的那个字段。
	var records []quakeRecord
	if err := json.Unmarshal(resp.Data, &records); err != nil {
		return nil, SearchFailure("quake", httpResp.StatusCode(),
			"quake returned a data shape this adapter does not understand: "+err.Error(), nil)
	}

	assets := q.parseResults(records)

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

// quakeRecord 是一条上游记录。
//
// 三层都带 Extra：item / service / http 各自把本层没声明的键收进来，而不是让
// encoding/json 静默丢掉。上游加字段不需要改这里就能被看见——这是 v1 的做法，
// 也是"闭枚举 + 猜字段名"这套写法的解药。
type quakeRecord struct {
	ID        string                 `json:"id"`
	IP        string                 `json:"ip"`
	Port      json.RawMessage        `json:"port"`
	Transport string                 `json:"transport"`
	Hostname  string                 `json:"hostname"`
	Domain    string                 `json:"domain"`
	URL       string                 `json:"url"`
	Response  string                 `json:"response"`
	Service   *quakeService          `json:"service"`
	Location  *quakeLocation         `json:"location"`
	Extra     map[string]interface{} `json:"-"`
}

func (q *quakeRecord) UnmarshalJSON(data []byte) error {
	type alias quakeRecord
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*q = quakeRecord(aux)
	q.Extra = extra
	return nil
}

type quakeService struct {
	Name       string                 `json:"name"`
	Banner     string                 `json:"banner"`
	Response   string                 `json:"response"`
	HTTP       *quakeHTTP             `json:"http"`
	StatusCode json.RawMessage        `json:"status_code"`
	Extra      map[string]interface{} `json:"-"`
}

func (s *quakeService) UnmarshalJSON(data []byte) error {
	type alias quakeService
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*s = quakeService(aux)
	s.Extra = extra
	return nil
}

type quakeHTTP struct {
	Title      string                 `json:"title"`
	Server     string                 `json:"server"`
	Host       string                 `json:"host"`
	Body       string                 `json:"body"`
	StatusCode json.RawMessage        `json:"status_code"`
	Extra      map[string]interface{} `json:"-"`
}

func (h *quakeHTTP) UnmarshalJSON(data []byte) error {
	type alias quakeHTTP
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*h = quakeHTTP(aux)
	h.Extra = extra
	return nil
}

type quakeLocation struct {
	CountryCode string                 `json:"country_code"`
	CountryCN   string                 `json:"country_cn"`
	ProvinceCN  string                 `json:"province_cn"`
	CityCN      string                 `json:"city_cn"`
	Extra       map[string]interface{} `json:"-"`
}

func (l *quakeLocation) UnmarshalJSON(data []byte) error {
	type alias quakeLocation
	var aux alias
	extra, err := rawUnknown(data, &aux)
	if err != nil {
		return err
	}
	*l = quakeLocation(aux)
	l.Extra = extra
	return nil
}

// parseResults 解析结果
func (q *QuakeAdapter) parseResults(data []quakeRecord) []*model.Asset {
	assets := make([]*model.Asset, 0, len(data))
	for _, r := range data {
		// 上游给的 id 形如 "www.example.com_443_tcp"，带传输协议：同一个端口上
		// tcp 与 quic 是两条不同服务，只用 ip_port 会把它们并成一条。上游没给
		// id 时（老版本或裁剪过的响应）退回 ip_port_transport。
		id := r.ID
		if id == "" {
			id = fmt.Sprintf("%s_%d_%s", r.IP, quakePort(r.Port), r.Transport)
		}

		// 三层 Extra 全并进来：上游在 item / service / http 任何一层加的字段都不
		// 会被 encoding/json 静默丢掉。嵌套层先并、顶层后并，同键时顶层赢。
		extra := map[string]interface{}{}
		if r.Location != nil {
			mergeExtra(extra, r.Location.Extra)
		}
		if r.Service != nil {
			mergeExtra(extra, r.Service.Extra)
			if r.Service.HTTP != nil {
				mergeExtra(extra, r.Service.HTTP.Extra)
			}
		}
		mergeExtra(extra, r.Extra)

		// 只有上游真的回来了才写。写空字符串会让下游读成"查过了，这家没有 ASN"，
		// 而实际原因是这次没点这个字段。
		if v := quakeRawText(r.Port); v != "" {
			extra["port"] = v
		}
		if r.Domain != "" {
			extra["domain"] = r.Domain
		}
		if r.URL != "" {
			extra["url"] = r.URL
		}
		if r.Transport != "" {
			extra["transport"] = r.Transport
		}
		if r.Hostname != "" {
			extra["hostname"] = r.Hostname
		}
		if r.ID != "" {
			extra["upstream_id"] = r.ID
		}
		if body, truncated := truncateAssetBody(quakeBody(r)); body != "" {
			extra["body"] = body
			if truncated {
				extra[ExtraBodyTruncatedKey] = true
			}
		}
		banner, bannerTruncated := truncateAssetBanner(quakeBanner(r.Service))
		if banner != "" && bannerTruncated {
			extra[ExtraBannerTruncatedKey] = true
		}

		asset := &model.Asset{
			ID:   "quake_" + id,
			IP:   r.IP,
			Port: quakePort(r.Port),
			// v1 用 service.name 当协议（"http/ssl" 这种，比 "tcp" 信息量大），
			// 没有 service.name 时才退回 transport。
			Protocol: quakeServiceName(r.Service, r.Transport),
			// v1 的 Host 取 firstNonEmpty(hostname, domain)；这里再加一层
			// service.http.host——它是上游真正握手的那个虚拟主机名，比 hostname
			// 更接近"这个资产对外叫什么"。
			Host:    quakeFirstNonEmpty(quakeHTTPHost(r.Service), r.Hostname, r.Domain),
			Server:  quakeHTTPServer(r.Service),
			Title:   quakeHTTPTitle(r.Service),
			Banner:  banner,
			Source:  "quake",
			Sources: []string{"quake"},
			Extra:   extra,
		}

		if code := quakeStatusCode(r.Service); code != 0 {
			asset.StatusCode = code
		}

		// location 的键名换成 executor.convertAssets 读的那几个：country /
		// region / city。中文名另存一份，不覆盖。
		if r.Location != nil {
			if r.Location.CountryCode != "" {
				extra["country"] = r.Location.CountryCode
			}
			if r.Location.CountryCN != "" {
				extra["country_cn"] = r.Location.CountryCN
			}
			if r.Location.ProvinceCN != "" {
				extra["region"] = r.Location.ProvinceCN
			}
			if r.Location.CityCN != "" {
				extra["city"] = r.Location.CityCN
			}
		}

		assets = append(assets, asset)
	}
	return assets
}

// quakeBody 取正文。HTTP 抓包正文最贴近浏览器实际收到的内容，其次才是服务级
// 与记录级的原始响应；三者不是同一层数据，不能拼接后当成一份正文。
func quakeBody(r quakeRecord) string {
	if r.Service != nil {
		if r.Service.HTTP != nil && strings.TrimSpace(r.Service.HTTP.Body) != "" {
			return r.Service.HTTP.Body
		}
		if strings.TrimSpace(r.Service.Response) != "" {
			return r.Service.Response
		}
	}
	return r.Response
}

func quakeBanner(service *quakeService) string {
	if service == nil {
		return ""
	}
	return service.Banner
}

// firstNonEmpty 返回第一个去空白后非空的字符串。
func quakeFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func quakeServiceName(service *quakeService, fallback string) string {
	if service != nil && service.Name != "" {
		return service.Name
	}
	return fallback
}

func quakeHTTPHost(service *quakeService) string {
	if service == nil || service.HTTP == nil {
		return ""
	}
	return service.HTTP.Host
}

func quakeHTTPServer(service *quakeService) string {
	if service == nil || service.HTTP == nil {
		return ""
	}
	return service.HTTP.Server
}

func quakeHTTPTitle(service *quakeService) string {
	if service == nil || service.HTTP == nil {
		return ""
	}
	return service.HTTP.Title
}

// quakeStatusCode 先看 http.status_code，没有再看 service.status_code——两个位置
// v1 都读，顺序也一致。
func quakeStatusCode(service *quakeService) int {
	if service == nil {
		return 0
	}
	if service.HTTP != nil {
		if code := int(quakeNumber(service.HTTP.StatusCode)); code > 0 {
			return code
		}
	}
	return int(quakeNumber(service.StatusCode))
}

// quakePort / quakeNumber / quakeRawText 处理"同一个值可能是数字也可能是数字
// 字符串"的情况。Quake 的 port 在实测报文里是数字（443），v1 的测试里又有
// "AS12345" 这种字符串形态的 asn，所以不写死类型。
func quakePort(raw json.RawMessage) int {
	return int(quakeNumber(raw))
}

func quakeNumber(raw json.RawMessage) float64 {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return 0
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}

func quakeRawText(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return text
}

func (q *QuakeAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	if !q.authed {
		return &QuotaStatus{
			Engine:    "quake",
			HasAPIKey: false,
		}, nil
	}

	var envelope struct {
		Code    any             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}

	httpResp, err := q.client.R().
		SetContext(ctx).
		Get(q.baseURL + "/v3/query/quakeToken")

	if err != nil {
		return nil, SearchFailure("quake", 0, "", RedactedRequestError("quake quota request failed", err))
	}
	// 非 200 时响应体里没有余额：过去这里不看状态码，503 会被解析成
	// remain=0，再被上层当成"额度耗尽"。查不到就是未知。
	if httpResp.StatusCode() != http.StatusOK {
		return nil, SearchFailure("quake", httpResp.StatusCode(), SanitizeBody(httpResp.String()), nil)
	}

	if err := json.Unmarshal(httpResp.Body(), &envelope); err != nil {
		return nil, SearchFailure("quake", httpResp.StatusCode(), "quake returned non-JSON quota response: "+SanitizeBody(httpResp.String()), err)
	}

	if !quakeSuccessCode(envelope.Code) {
		return nil, SearchFailure("quake", quakeErrorStatus(envelope.Code), envelope.Message, nil)
	}

	var data struct {
		Quota struct {
			Remain int `json:"remain"`
			Total  int `json:"total"`
		} `json:"quota"`
	}
	if len(envelope.Data) > 0 && string(envelope.Data) != "null" {
		if err := json.Unmarshal(envelope.Data, &data); err != nil {
			return nil, SearchFailure("quake", httpResp.StatusCode(), "decode quake quota data failed: "+err.Error(), err)
		}
	}

	return &QuotaStatus{
		Engine:        "quake",
		HasAPIKey:     true,
		APIKeyBalance: float64(data.Quota.Remain),
		BalanceKnown:  true,
		LastCheckTime: time.Now(),
	}, nil
}
