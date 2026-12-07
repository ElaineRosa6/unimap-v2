package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// Censys Platform API v3 的两个端点。
//
// 它们的能力不一样，这是本适配器最重要的一个事实：搜索要 Starter 及以上档位
// （Free 档 403，body 里写 "requires an organization ID"），按 IP 查资产详情
// Free 档就能用。所以"查不到"和"这个档位不提供搜索"必须分开报——把后者说成
// 前者，等于告诉使用者"这个 IP 在 Censys 上没有数据"。
const (
	censysSearchPath = "/v3/global/search/query"
	censysAssetPath  = "/v3/global/asset/host/"
)

// CensysSearchUnavailableMarker 是 Free 档搜索被拒时上游返回的那句话。它出现在
// 403 的响应体里，是把"档位不支持"和"这把凭据无效"分开的唯一依据。
const CensysSearchUnavailableMarker = "requires an organization ID"

// CensysDefaultBaseURL 是 Platform API v3 的根地址。v1 的 search.censys.io 是
// 旧的 Search v2，字段模型与 v3 不同，不沿用。
const CensysDefaultBaseURL = "https://api.platform.censys.io"

// CensysAdapter 是 Censys Platform API v3 适配器。
type CensysAdapter struct {
	baseAdapter
	// credentialID 是这把凭据在池里的槽位 id。档位记忆按它索引：换一把 Starter
	// 档的 Key 要重新探测，不能因为上一把是 Free 就永久不给搜索。
	credentialID string
}

// NewCensysAdapter 用一把 Personal Access Token 建适配器。
func NewCensysAdapter(apiKey string) *CensysAdapter {
	return NewCensysAdapterWithBaseURL(apiKey, "")
}

// NewCensysAdapterWithBaseURL 与 NewCensysAdapter 相同，但允许覆盖根地址（自建
// 代理或测试用）。留空时用 Platform v3 的官方地址。
func NewCensysAdapterWithBaseURL(apiKey, baseURL string) *CensysAdapter {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = CensysDefaultBaseURL
	}
	return &CensysAdapter{
		baseAdapter: baseAdapter{
			meta: EngineMeta{
				Name:       "censys",
				Type:       EngineTypeAPI,
				AuthMethod: AuthMethodAPIKey,
				RateLimit: RateLimitConfig{
					// 档位不同、额度不同，这里只写"保守起步"：具体额度由上游按计划
					// 给，硬编码一个数字会变成一句谎话。
					QPS:               1,
					RequestsPerMinute: 60,
				},
				CostModel: CostModel{CostPerQuery: 1.0},
				Enabled:   true,
			},
			apiKey:  strings.TrimSpace(apiKey),
			baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
			client:  resty.New().SetTimeout(30 * time.Second),
			authed:  strings.TrimSpace(apiKey) != "",
		},
		credentialID: "censys#legacy",
	}
}

// SetCredentialID 告诉适配器自己在池里的槽位 id。档位记忆按槽位记，池子建成员
// 时调用它。
func (c *CensysAdapter) SetCredentialID(id string) {
	if trimmed := strings.TrimSpace(id); trimmed != "" {
		c.credentialID = trimmed
	}
}

// Capabilities 返回该引擎的能力与语法速查表，逐条对照仓库内 2026-08-10 版的
// 《Censys查询语法及API文档》写成；官方平台语法与档位会变，改这里之前先复核。
//
// supported_fields 会随档位探测结果变化：这把凭据不能搜索时，它说明"当前档位
// 只支持按 ID 查资产"，而不是照抄一份用不了的能力表。
func (c *CensysAdapter) Capabilities() EngineCapabilities {
	probe := c.Probe()
	capabilities := EngineCapabilities{
		Name:           "Censys",
		PrecisionTiers: precisionTiers("censys"),
		QuerySyntax: QuerySyntaxInfo{
			Operators:       `= != (比较)  : (嵌套字段匹配)  and / or / not (布尔，小写)  () (分组)`,
			FieldFormat:     `host.<字段>: <值>` + `，比较用 = / !=，不要用 :`,
			Quoting:         `字符串值加双引号：host.services.protocol = "SSH"；数字与布尔不加：host.services.port = 443`,
			ExampleSimple:   `host.ip = 8.8.8.8`,
			ExampleCombined: `host.services: (protocol = "SSH" and not port = 22)`,
			ExampleComplex:  `host.services: (protocol = "HTTP" and port = 443) and host.location.country_code = "US"`,
			Notes:           `CenQL 的嵌套写法是关键：host.services: (...) 才能把协议和端口关联到同一个服务上，写成 host.services.protocol = "SSH" and host.services.port = 8080 会匹配"一台主机上恰好有这两个服务"而不是"同一个服务"。搜索端点按页返回，翻页用响应里的 page_token，不是 page 参数。`,
			Provenance:      syntaxProvenanceCensys,
		},
		SupportedFields: []string{"host.ip", "host.services.port", "host.services.protocol", "host.services.transport_protocol", "host.services.service_name", "host.services.software.product", "host.services.endpoints.http.html_title", "host.services.endpoints.http.status_code", "host.services.endpoints.http.headers.server", "host.services.tls.certificates.leaf.subject.common_name", "host.location.country_code", "host.location.city", "host.autonomous_system.asn", "host.autonomous_system.name", "host.dns.names"},
		Strengths:       []string{"服务与端点级数据（不止端口）", "TLS 证书详情", "协议识别与版本", "CenQL 嵌套查询能精确限定同一服务"},
		RateLimit:       c.meta.RateLimit,
		CostModel:       c.meta.CostModel,
	}
	if !probe.SearchAvailable {
		capabilities.SupportedFields = []string{"host.ip"}
		capabilities.Strengths = []string{"按 IP 查单台主机的资产详情（当前凭据档位支持）"}
		capabilities.QuerySyntax.Notes = "当前凭据档位不提供搜索端点（Free 档只能按 IP 查资产详情）。" +
			"上面的 CenQL 速查表在换成 Starter 及以上档位的凭据后才用得上；" +
			"在那之前请不要把本引擎的搜索写成\"没查到\"，它根本没发出查询。" +
			"档位说明：" + probe.Reason
		// 来源标注要跟着改写，不能留着那句"按 IP 查主机实测过"就收尾：眼下这张
		// CenQL 表一条都没被走过，留着会让人以为换档位就等于表被验证过。
		capabilities.QuerySyntax.Provenance = syntaxProvenanceCensys +
			"当前档位下 CenQL 一条都没走过：按 IP 查主机这条路实测过，速查表本身仍是誊写的。"
	}
	return capabilities
}

func (c *CensysAdapter) Authenticate(ctx context.Context) error {
	// 这里不主动打上游：判断凭据是否可用要花一次请求，而档位差异让"打哪个端点"
	// 本身就是个问题。配了 PAT 就算已认证，真实可用性由第一次真实查询证明。
	if c.apiKey == "" {
		return ErrAuthenticationFailed
	}
	c.authed = true
	return nil
}

// Search 执行 CenQL 查询。当前凭据档位不支持搜索时，返回明确的"档位不支持"，
// 不是空结果：这两件事对使用者的含义完全不同。
func (c *CensysAdapter) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	if !c.IsAuthenticated() {
		return nil, ErrAuthenticationFailed
	}
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("censys: query is required")
	}
	if probe := c.Probe(); !probe.SearchAvailable {
		return nil, c.searchUnavailableError(probe)
	}

	pageSize := opts.EffectivePageSize(50, 100)
	payload := map[string]interface{}{
		"query":     query,
		"page_size": pageSize,
	}
	// v3 用 page_token 翻页，不是页码；本仓库不做自动翻页，所以只请求第一页。
	// 调用方要更多结果时按 page_token 自己续，这一点写进能力表。
	body, status, err := c.postJSON(ctx, censysSearchPath, payload)
	if err != nil {
		return nil, err
	}
	if status == http.StatusForbidden && c.looksLikeTierRestriction(body) {
		c.markSearchUnavailable(body)
		return nil, c.searchUnavailableError(c.Probe())
	}
	if status != http.StatusOK {
		return nil, c.statusError(status, body)
	}

	var decoded censysSearchResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, decodeFailure("search", err)
	}
	c.markSearchAvailable()
	hits := decoded.Result.Hits
	assets := make([]*model.Asset, 0, len(hits))
	for index := range hits {
		assets = append(assets, censysAssetsFromHost(&hits[index], c.probeCredentialID())...)
	}
	upstreamTotal := 0
	upstreamTotalKnown := false
	if decoded.Result.Total != nil {
		upstreamTotal = *decoded.Result.Total
		upstreamTotalKnown = true
	}
	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               1,
			PageSize:           pageSize,
			UpstreamTotal:      upstreamTotal,
			UpstreamTotalKnown: upstreamTotalKnown,
		},
		Stats: &SearchStats{EnginesUsed: []string{"censys"}, Channel: "api"},
	}
	result.FinishPagination()
	if decoded.Result.NextPageToken != "" {
		result.Pagination.HasMore = true
		result.Pagination.HasMoreKnown = true
		result.Pagination.Truncated = true
		result.Pagination.StopReason = StopReasonPageLimit
	} else if upstreamTotalKnown {
		result.Pagination.HasMore = len(hits) < upstreamTotal
		result.Pagination.HasMoreKnown = true
		result.Pagination.Truncated = result.Pagination.HasMore
		if result.Pagination.HasMore {
			result.Pagination.StopReason = StopReasonPageLimit
		} else {
			result.Pagination.StopReason = StopReasonComplete
		}
	}
	return result, nil
}

// Lookup 按 IP 读一台主机的资产详情。这是 Free 档唯一支持的读取方式，也是本
// 适配器在 Free 凭据下真正能交付的能力。
func (c *CensysAdapter) Lookup(ctx context.Context, ip string) (*SearchResult, error) {
	if !c.IsAuthenticated() {
		return nil, ErrAuthenticationFailed
	}
	target := strings.TrimSpace(ip)
	if net.ParseIP(target) == nil {
		return nil, fmt.Errorf("censys: %q is not an IP address", ip)
	}
	body, status, err := c.getJSON(ctx, censysAssetPath+url.PathEscape(target))
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, c.statusError(status, body)
	}
	var decoded censysHostResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, decodeFailure("host", err)
	}
	if strings.TrimSpace(decoded.Result.Resource.IP) == "" {
		return nil, BusinessFailure("censys", "censys host response carried no resource")
	}
	assets := censysAssetsFromHost(&decoded.Result.Resource, c.probeCredentialID())
	result := &SearchResult{
		Assets: assets,
		Pagination: Pagination{
			Page:               1,
			PageSize:           len(assets),
			UpstreamTotal:      len(assets),
			UpstreamTotalKnown: true,
		},
		Stats: &SearchStats{EnginesUsed: []string{"censys"}, Channel: "api"},
	}
	result.FinishPagination()
	return result, nil
}

// GetQuota 报告额度。Censys 的额度按 Credits 与计划走，没有稳定的余额端点，
// 所以这里如实说"未知"，不编一个数字。
func (c *CensysAdapter) GetQuota(ctx context.Context) (*QuotaStatus, error) {
	status := &QuotaStatus{
		Engine:        "censys",
		HasAPIKey:     c.IsAuthenticated(),
		BalanceKnown:  false,
		LastCheckTime: time.Now(),
	}
	probe := c.Probe()
	if !probe.SearchAvailable {
		status.Error = "当前凭据档位不提供搜索端点：" + probe.Reason
	}
	return status, nil
}

// postJSON 发一次 JSON POST，返回状态码与响应体。
func (c *CensysAdapter) postJSON(ctx context.Context, path string, payload interface{}) ([]byte, int, error) {
	response, err := c.client.R().
		SetContext(ctx).
		SetHeader("Accept", "application/json").
		SetHeader("Authorization", "Bearer "+c.apiKey).
		SetBody(payload).
		Post(c.baseURL + path)
	return c.classifyResponse(response, err)
}

func (c *CensysAdapter) getJSON(ctx context.Context, path string) ([]byte, int, error) {
	response, err := c.client.R().
		SetContext(ctx).
		SetHeader("Accept", "application/json").
		SetHeader("Authorization", "Bearer "+c.apiKey).
		Get(c.baseURL + path)
	return c.classifyResponse(response, err)
}

// classifyResponse 把一次 HTTP 往返翻译成"状态码 + body"或一个已分类的错误。
// 取消与超时不带凭据结论，交给 ClassifyCredentialFailure 保持原样。
func (c *CensysAdapter) classifyResponse(response *resty.Response, err error) ([]byte, int, error) {
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, err
		}
		redacted := RedactedRequestError("censys api request failed", err)
		if response == nil {
			return nil, 0, redacted
		}
		return nil, response.StatusCode(), SearchFailure("censys", 0, "", redacted)
	}
	return response.Body(), response.StatusCode(), nil
}

func (c *CensysAdapter) statusError(status int, body []byte) error {
	message := c.upstreamMessage(body)
	return SearchFailure("censys", status, message, nil)
}

// decodeFailure 把"上游报文解析不了"报成一个带原因的上游故障：对不上的是本地
// 结构体定义，得让人看得见是哪一段对不上，只说一句"解析失败"等于让人去猜。
func decodeFailure(what string, cause error) *CredentialError {
	return SearchFailure("censys", 0, "decode censys "+what+" response failed: "+cause.Error(), cause)
}

// upstreamMessage 取上游错误信息里的人话。Censys 的 403 用 detail 字段，其他
// 错误用 error / message；一并尝试，取不到就退回被脱敏的响应片段。
func (c *CensysAdapter) upstreamMessage(body []byte) string {
	var decoded struct {
		Detail  string `json:"detail"`
		Error   string `json:"error"`
		Message string `json:"message"`
		Title   string `json:"title"`
	}
	if err := json.Unmarshal(body, &decoded); err == nil {
		for _, candidate := range []string{decoded.Detail, decoded.Error, decoded.Message, decoded.Title} {
			if strings.TrimSpace(candidate) != "" {
				return strings.TrimSpace(candidate)
			}
		}
	}
	return SanitizeBody(string(body))
}

func (c *CensysAdapter) looksLikeTierRestriction(body []byte) bool {
	return strings.Contains(c.upstreamMessage(body), CensysSearchUnavailableMarker) ||
		strings.Contains(string(body), CensysSearchUnavailableMarker)
}

// searchUnavailableError 是"档位不支持搜索"的对外表达。它按 FailureForbidden
// 分类：凭据本身有效（401 才算无效），问题在账号档位，换一把同档位的 Key 也一样
// 不能搜，所以池子既不轮换、也不该给这把 Key 记冷却。文案必须说清这不是"没搜到"。
func (c *CensysAdapter) searchUnavailableError(probe CensysTierProbe) error {
	message := fmt.Sprintf("censys: search is unavailable for credential %s (upstream tier restriction: %s); "+
		"this is not an empty result set — the query was never sent. Asset lookup by IP still works",
		probe.CredentialID, probe.Reason)
	return SearchFailureWithKind("censys", FailureForbidden, http.StatusForbidden, message, nil)
}

// CensysTierProbe 是一次档位探测的结论。
type CensysTierProbe struct {
	CredentialID string
	// SearchAvailable 为 true 表示上一次真实搜索被上游接受了。
	SearchAvailable bool
	// Probed 为 true 表示有过一次探测；false + SearchAvailable false 是"还没试过"。
	Probed bool
	// Reason 是上游给出的原话（档位限制时），或本地说明。
	Reason string
	// ProbedAt 是探测时间。档位可能因为升级而变化，所以结论带时间戳。
	ProbedAt time.Time
}

// probeCredentialID 返回这次探测归属的槽位 id。
func (c *CensysAdapter) probeCredentialID() string {
	if id := strings.TrimSpace(c.credentialID); id != "" {
		return id
	}
	return "censys#legacy"
}

// Probe 返回当前槽位的档位结论。没探测过时 Probed=false、SearchAvailable=true
// （"还没被拒绝过"）：首次搜索被拒时再翻成 false。
func (c *CensysAdapter) Probe() CensysTierProbe {
	id := c.probeCredentialID()
	censysTierMemory.mu.Lock()
	defer censysTierMemory.mu.Unlock()
	entry, ok := censysTierMemory.entries[id]
	if !ok {
		return CensysTierProbe{CredentialID: id, SearchAvailable: true}
	}
	return CensysTierProbe{
		CredentialID:    id,
		SearchAvailable: entry.searchAvailable,
		Probed:          true,
		Reason:          entry.reason,
		ProbedAt:        entry.probedAt,
	}
}

func (c *CensysAdapter) markSearchAvailable() {
	id := c.probeCredentialID()
	censysTierMemory.mu.Lock()
	defer censysTierMemory.mu.Unlock()
	censysTierMemory.entries[id] = censysTierEntry{searchAvailable: true, probedAt: time.Now()}
}

func (c *CensysAdapter) markSearchUnavailable(body []byte) {
	id := c.probeCredentialID()
	reason := c.upstreamMessage(body)
	censysTierMemory.mu.Lock()
	defer censysTierMemory.mu.Unlock()
	censysTierMemory.entries[id] = censysTierEntry{searchAvailable: false, reason: reason, probedAt: time.Now()}
}

// censysTierMemory 记录"哪个槽位的凭据不能搜索"。
//
// 它按槽位 id 索引而不是按适配器实例：配置热更新会重建适配器，档位结论不该
// 因此丢掉；换一把 Key（不同 id）则是全新探测，不会继承上一把的结论。
type censysTierMemoryStore struct {
	mu      sync.Mutex
	entries map[string]censysTierEntry
}

type censysTierEntry struct {
	searchAvailable bool
	reason          string
	probedAt        time.Time
}

var censysTierMemory = &censysTierMemoryStore{entries: map[string]censysTierEntry{}}

// ResetCensysTierMemory 清空档位记忆，只给测试用：包级状态必须在用例之间隔离，
// 否则"Free 档"用例会把后面的"Starter 档"用例带偏。
func ResetCensysTierMemory() {
	censysTierMemory.mu.Lock()
	defer censysTierMemory.mu.Unlock()
	censysTierMemory.entries = map[string]censysTierEntry{}
}

// censysSearchResponse 是 v3 搜索响应的本地结构。
//
// 字段名按官方 Platform v3 文档与 v1 适配器推断，**未经实测**：2026-09-19 本机
// 这把凭据是 Free 档，搜索端点 403，一条真实命中都没拿到过。换成 Starter 及以上
// 档位的凭据、第一次搜索真正走通时，要用真实报文复核这三个字段名。同一份文档里
// 的 Lookup 路径是实测过的（见 censysHostResponse）。
type censysSearchResponse struct {
	Result struct {
		Hits []censysHostResource `json:"hits"`
		// Total 是上游报告的总数；缺失或 0 与"确实没有"不是一回事。
		Total *int `json:"total"`
		// NextPageToken 是 v3 的翻页游标，本适配器不自动翻页，只原样交给调用方。
		NextPageToken string `json:"next_page_token"`
	} `json:"result"`
}

// censysHostResponse 是 v3 单资产响应的本地结构：{"result":{"resource":{...}}}。
type censysHostResponse struct {
	Result struct {
		Resource censysHostResource `json:"resource"`
	} `json:"result"`
}

// censysHostResource 是一台主机。只声明用得上的字段；服务条目的原始 JSON 由
// censysService 自己保管，未声明的服务字段因此不会静默消失。
type censysHostResource struct {
	IP               string                  `json:"ip"`
	ServiceCount     int                     `json:"service_count"`
	Services         []censysService         `json:"services"`
	Location         *censysLocation         `json:"location"`
	AutonomousSystem *censysAutonomousSystem `json:"autonomous_system"`
	DNS              *censysDNS              `json:"dns"`
	LastUpdatedAt    string                  `json:"last_updated_at"`
}

type censysLocation struct {
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
	Province    string `json:"province"`
	City        string `json:"city"`
}

type censysAutonomousSystem struct {
	ASN         json.Number `json:"asn"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	CountryCode string      `json:"country_code"`
}

type censysDNS struct {
	Names []string `json:"names"`
}

// censysService 是一个服务条目。本地结构体只声明用得上的字段，没声明的留在
// Unknown 里进资产 extra：上游加字段时不能静默丢掉，但不整段照抄——实测报文里
// endpoints[].http.body 一条就有几百字节，抄进每条资产会让每次响应膨胀。
type censysService struct {
	Port              json.Number                `json:"port"`
	Protocol          string                     `json:"protocol"`
	TransportProtocol string                     `json:"transport_protocol"`
	ServiceName       string                     `json:"service_name"`
	ScanTime          string                     `json:"scan_time"`
	Software          []censysSoftware           `json:"software"`
	Endpoints         []censysEndpoint           `json:"endpoints"`
	TLS               *censysTLS                 `json:"tls"`
	Unknown           map[string]json.RawMessage `json:"-"`
}

// censysDeclaredServiceFields 是 censysService 已声明的键，用来把"没声明的字段"
// 从原始 JSON 里挑出来。
var censysDeclaredServiceFields = []string{
	"port", "protocol", "transport_protocol", "service_name", "scan_time",
	"software", "endpoints", "tls",
}

// UnmarshalJSON 解析本地声明的字段，并把没有声明的键单独留下。
func (s *censysService) UnmarshalJSON(data []byte) error {
	type declared censysService
	var fields declared
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for _, key := range censysDeclaredServiceFields {
		delete(all, key)
	}
	*s = censysService(fields)
	if len(all) > 0 {
		s.Unknown = all
	}
	return nil
}

type censysSoftware struct {
	Product string `json:"product"`
	Vendor  string `json:"vendor"`
	Version string `json:"version"`
}

// censysEndpoint 是一个端点。字段名以 2026-09-19 的真实报文为准。
type censysEndpoint struct {
	Hostname          string      `json:"hostname"`
	Port              json.Number `json:"port"`
	Path              string      `json:"path"`
	EndpointType      string      `json:"endpoint_type"`
	TransportProtocol string      `json:"transport_protocol"`
	ScanTime          string      `json:"scan_time"`
	HTTP              *censysHTTP `json:"http"`
}

// censysHTTP 是一个 HTTP 端点。headers 的实测形状是
// {"<Header-Name>": {"headers": ["<value>", ...]}}——值还要再包一层数组，声明成
// map[string]string 会让整段主机报文的解析直接失败（2026-09-19 踩过）。
type censysHTTP struct {
	URI          string                        `json:"uri"`
	Protocol     string                        `json:"protocol"`
	StatusCode   int                           `json:"status_code"`
	StatusReason string                        `json:"status_reason"`
	Body         string                        `json:"body"`
	HTMLTitle    string                        `json:"html_title"`
	HTMLTags     []string                      `json:"html_tags"`
	Headers      map[string]censysHeaderValues `json:"headers"`
}

// censysHeaderValues 是一个响应头的值：上游把值包在 headers 数组里。
type censysHeaderValues struct {
	Values []string `json:"headers"`
}

type censysTLS struct {
	Certificates struct {
		Leaf struct {
			Subject struct {
				CommonName string `json:"common_name"`
			} `json:"subject"`
			Issuer struct {
				CommonName string `json:"common_name"`
			} `json:"issuer"`
			Fingerprint string `json:"fingerprint_sha256"`
		} `json:"leaf"`
	} `json:"certificates"`
}

// censysAssetsFromHost 把一台主机摊成资产：每个服务一条，主机级信息（IP、归属、
// DNS 名）并入每条。没有服务时仍然产出一条主机级资产——"查到这台主机"本身是
// 结果，不该被丢掉。
func censysAssetsFromHost(host *censysHostResource, credentialID string) []*model.Asset {
	if host == nil || strings.TrimSpace(host.IP) == "" {
		return nil
	}
	shared := censysSharedFields(host)
	assets := make([]*model.Asset, 0, len(host.Services)+1)
	for index := range host.Services {
		service := &host.Services[index]
		extra := copyExtra(shared)
		extra["censys_service"] = censysServiceExtra(service)
		// 服务级没声明的键同时扁平并进来：只塞进 censys_service.unknown 的话，
		// 下游 correlationFingerprints 从 Extra 顶层按键名找 cert / icon，
		// 埋在两层下面的值它够不着。
		mergeFlatUnknown(extra, service.Unknown)
		if cert := censysCertFingerprint(service); cert != "" {
			extra["cert"] = cert
		}
		if body, truncated := truncateAssetBody(censysServiceBody(service)); body != "" {
			extra["body"] = body
			if truncated {
				extra[ExtraBodyTruncatedKey] = true
			}
		}
		banner, bannerTruncated := truncateAssetBanner(censysServiceBanner(service))
		if banner != "" && bannerTruncated {
			extra[ExtraBannerTruncatedKey] = true
		}
		primaryHost := censysPrimaryHost(host)
		asset := &model.Asset{
			ID:       censysAssetID(host.IP, service),
			IP:       host.IP,
			Port:     censysPort(service),
			Protocol: censysServiceProtocol(service),
			Host:     primaryHost,
			Title:    censysServiceTitle(service),
			Server:   censysServiceServer(service),
			Banner:   banner,
			Source:   "censys",
			Sources:  []string{"censys"},
			Extra:    extra,
		}
		asset.Extra["credential_id"] = credentialID
		assets = append(assets, asset)
	}
	if len(assets) == 0 {
		asset := &model.Asset{
			ID:      censysAssetID(host.IP, nil),
			IP:      host.IP,
			Host:    censysPrimaryHost(host),
			Source:  "censys",
			Sources: []string{"censys"},
			Extra:   copyExtra(shared),
		}
		asset.Extra["credential_id"] = credentialID
		assets = append(assets, asset)
	}
	sort.SliceStable(assets, func(i, j int) bool {
		if assets[i].Port != assets[j].Port {
			return assets[i].Port < assets[j].Port
		}
		return assets[i].Protocol < assets[j].Protocol
	})
	return assets
}

// censysServiceBody 返回服务下第一个非空 HTTP 正文。一个服务可能有多个端点，
// 本地资产模型只有一份正文；取端口上最先给出的那个，后端按端口排序后结果稳定。
func censysServiceBody(service *censysService) string {
	for _, endpoint := range service.Endpoints {
		if endpoint.HTTP != nil && strings.TrimSpace(endpoint.HTTP.Body) != "" {
			return endpoint.HTTP.Body
		}
	}
	return ""
}

// censysServiceBanner 组装状态行与响应头。Censys 不直接给一段原始 Banner，
// 但状态行和 headers 都在响应里；拼起来比只留响应头更接近使用者核对服务时
// 预期看到的原文，同时仍能明确知道哪些内容来自上游、没有被改写。
func censysServiceBanner(service *censysService) string {
	for _, endpoint := range service.Endpoints {
		if endpoint.HTTP == nil {
			continue
		}
		httpInfo := endpoint.HTTP
		protocol := strings.TrimSpace(httpInfo.Protocol)
		if protocol == "" {
			protocol = "HTTP"
		}
		status := ""
		if httpInfo.StatusCode > 0 {
			status = strings.TrimSpace(fmt.Sprintf("%s %d %s", protocol, httpInfo.StatusCode, strings.TrimSpace(httpInfo.StatusReason)))
		}
		if len(httpInfo.Headers) == 0 {
			if status != "" {
				return status
			}
			continue
		}
		var banner strings.Builder
		banner.WriteString(status)
		names := make([]string, 0, len(httpInfo.Headers))
		for name := range httpInfo.Headers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			for _, value := range httpInfo.Headers[name].Values {
				if banner.Len() > 0 {
					banner.WriteString("\r\n")
				}
				banner.WriteString(name)
				banner.WriteString(": ")
				banner.WriteString(strings.TrimSpace(value))
			}
		}
		if result := strings.TrimSpace(banner.String()); result != "" {
			return result
		}
	}
	return ""
}

// censysSharedFields 是主机级的公共字段，服务级条目与主机级条目都要带上。
func censysSharedFields(host *censysHostResource) map[string]interface{} {
	shared := map[string]interface{}{
		"censys_service_count": host.ServiceCount,
	}
	if host.Location != nil {
		shared["country"] = host.Location.Country
		shared["country_code"] = host.Location.CountryCode
		shared["province"] = host.Location.Province
		shared["city"] = host.Location.City
	}
	if host.AutonomousSystem != nil {
		shared["asn"] = strings.TrimSpace(host.AutonomousSystem.ASN.String())
		shared["org"] = firstNonEmpty(host.AutonomousSystem.Name, host.AutonomousSystem.Description)
	}
	if host.DNS != nil && len(host.DNS.Names) > 0 {
		shared["hostnames"] = host.DNS.Names
		shared["host"] = host.DNS.Names[0]
	}
	if host.LastUpdatedAt != "" {
		shared["censys_last_updated_at"] = host.LastUpdatedAt
	}
	return shared
}

func censysPrimaryHost(host *censysHostResource) string {
	if host == nil || host.DNS == nil || len(host.DNS.Names) == 0 {
		return ""
	}
	return strings.TrimSpace(host.DNS.Names[0])
}

// censysAssetID 用 ip:port 标识一个服务；同一个端口可能同时有 tcp 与 udp 两条
// 服务（实测 8.8.8.8 的 53 就是），所以带上传输协议，避免两条被去重成一条。
func censysAssetID(ip string, service *censysService) string {
	if service == nil {
		return ip
	}
	if transport := strings.ToLower(strings.TrimSpace(service.TransportProtocol)); transport != "" {
		return fmt.Sprintf("%s:%d/%s", ip, censysPort(service), transport)
	}
	return fmt.Sprintf("%s:%d", ip, censysPort(service))
}

func censysPort(service *censysService) int {
	if service == nil {
		return 0
	}
	port, err := strconv.Atoi(strings.TrimSpace(service.Port.String()))
	if err != nil {
		return 0
	}
	return port
}

// censysServiceProtocol 取服务的协议名。实测有的服务 protocol 是 "UNKNOWN"
// （8.8.8.8 的 443/quic 那条就是），这时用传输层协议顶上——把 "UNKNOWN" 原样
// 交给使用者等于什么都没说。
func censysServiceProtocol(service *censysService) string {
	protocol := strings.TrimSpace(service.Protocol)
	if protocol != "" && !strings.EqualFold(protocol, "UNKNOWN") {
		return protocol
	}
	if transport := strings.TrimSpace(service.TransportProtocol); transport != "" {
		return strings.ToUpper(transport)
	}
	return protocol
}

// censysServiceExtra 是资产 extra 里的 censys_service：本地已声明、资产模型放不下
// 的服务级信息，加上上游新增、本地还没声明的字段（放进 unknown，不静默丢掉）。
func censysServiceExtra(service *censysService) map[string]interface{} {
	detail := map[string]interface{}{
		"protocol":           service.Protocol,
		"transport_protocol": service.TransportProtocol,
		"scan_time":          service.ScanTime,
	}
	if service.ServiceName != "" {
		detail["service_name"] = service.ServiceName
	}
	if len(service.Software) > 0 {
		detail["software"] = service.Software
	}
	if service.TLS != nil {
		detail["tls"] = service.TLS
	}
	if len(service.Unknown) > 0 {
		detail["unknown"] = service.Unknown
	}
	return detail
}

// censysCertFingerprint 取 tls.certificates.leaf.fingerprint_sha256。
// precisionTiers 把这个字段列为 Censys 的高精度字段（censys.go:72-76），
// censysTLS 也声明了它，但它只出现在嵌套的 censys_service.tls 里——
// correlationFingerprints 从 Extra 顶层按键名找 cert，必须显式提出来。
func censysCertFingerprint(service *censysService) string {
	if service.TLS == nil {
		return ""
	}
	return strings.TrimSpace(service.TLS.Certificates.Leaf.Fingerprint)
}

// censysServiceTitle 优先用上游给的 html_title；实测非 200 的页面没有这个字段，
// 标题只出现在 html_tags 的 <TITLE> 里，所以再从那里取一次。
func censysServiceTitle(service *censysService) string {
	for _, endpoint := range service.Endpoints {
		if endpoint.HTTP == nil {
			continue
		}
		if title := strings.TrimSpace(endpoint.HTTP.HTMLTitle); title != "" {
			return title
		}
		if title := censysTitleFromTags(endpoint.HTTP.HTMLTags); title != "" {
			return title
		}
	}
	return ""
}

// censysTitleFromTags 从 html_tags 里挑出 <title> 标签并取其中的文本。
func censysTitleFromTags(tags []string) string {
	for _, tag := range tags {
		lowered := strings.ToLower(tag)
		start := strings.Index(lowered, "<title")
		if start < 0 {
			continue
		}
		rest := tag[start:]
		open := strings.Index(rest, ">")
		if open < 0 {
			continue
		}
		body := rest[open+1:]
		if end := strings.Index(strings.ToLower(body), "</title>"); end >= 0 {
			body = body[:end]
		}
		if title := strings.TrimSpace(body); title != "" {
			return title
		}
	}
	return ""
}

// censysServiceServer 取响应头里的 Server。键的大小写由上游决定（实测是
// "Server"），按大小写不敏感查。
func censysServiceServer(service *censysService) string {
	for _, endpoint := range service.Endpoints {
		if endpoint.HTTP == nil {
			continue
		}
		if server := censysHeaderValue(endpoint.HTTP.Headers, "server"); server != "" {
			return server
		}
	}
	return ""
}

func censysHeaderValue(headers map[string]censysHeaderValues, name string) string {
	for key, values := range headers {
		if !strings.EqualFold(key, name) {
			continue
		}
		for _, value := range values.Values {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func copyExtra(source map[string]interface{}) map[string]interface{} {
	cloned := make(map[string]interface{}, len(source)+1)
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}
