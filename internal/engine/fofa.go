package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/go-resty/resty/v2"
)

// fofaFieldsBase 是任何 Key 都能用的十个字段。body、icon_hash 与 cert 是三类
// 需要额外权益的内容，所以按能力拆成四档：全量、仅正文、仅指纹、基础。
// 分档原因见 FofaAdapter.activeFields。
//
// 字段表同时是请求时提交的 fields 参数和解析时的列序依据，两处共用一个来源是
// 故意的：过去 fields 查询参数和 parseResults 里的列序号各写一份，改一处漏一处
// 就会让整列错位——而错位不报错，只会安静地产出"把 server 当 title"这种数据。
// v1 的 fofaRowToItem 同样按字段名而不是列序号取值。
var (
	fofaFieldsBase = []string{
		"ip", "port", "protocol", "host", "title", "server", "header",
		"country_name", "region", "city",
	}
	fofaFieldsBody         = append(append([]string{}, fofaFieldsBase...), "body")
	fofaFieldsFingerprints = append(append([]string{}, fofaFieldsBase...), "icon_hash", "cert")
	fofaFieldsFull         = append(append([]string{}, fofaFieldsBody...), "icon_hash", "cert")
	fofaFieldTiers         = [][]string{fofaFieldsFull, fofaFieldsBody, fofaFieldsFingerprints, fofaFieldsBase}
)

// FofaAdapter is the FOFA engine adapter for v2.0
type FofaAdapter struct {
	baseAdapter
	email string

	// fieldsMu 保护 fieldsTier：执行层会并发搜同一台适配器（executor 每个
	// 查询一个 goroutine，池子成员是共享的）。
	fieldsMu sync.Mutex
	// fieldsTier 是下一次请求应直接使用的档位下标。遇到字段权限错误时逐档
	// 后移，并把结论记在这里。见 activeFields。
	fieldsTier int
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
		baseAdapter: baseAdapter{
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
			baseURL: baseURL,
			client:  resty.New().SetTimeout(30 * time.Second),
			authed:  apiKey != "" && (!requiresEmail || email != ""),
		},
		email: email,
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
			Provenance:      syntaxProvenanceFofa,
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

// activeFields 返回这台适配器现在该请求的字段表及其档位下标。
//
// FOFA 按请求的字段列表返回列，而 body、icon_hash 与 cert 要额外权限（错误码
// 820001）。任一列无权限都会让整次请求失败，所以先用全量档试，撞到权限错就按
// 四档顺序降级。只降到基础档会让"有正文权益、没有指纹权益"的 Key 丢掉正文，
// 因此正文档与指纹档必须分开。
func (f *FofaAdapter) activeFields() ([]string, int) {
	f.fieldsMu.Lock()
	defer f.fieldsMu.Unlock()
	if f.fieldsTier < 0 || f.fieldsTier >= len(fofaFieldTiers) {
		f.fieldsTier = len(fofaFieldTiers) - 1
	}
	return fofaFieldTiers[f.fieldsTier], f.fieldsTier
}

// rememberFieldsDegraded 记住这个档位用不了，并返回下一档下标。已经到基础档时
// 返回 false：那说明问题不只是字段权益。
//
// 结论只存在适配器上：配置热更新会重建适配器，重建后第一次搜索仍要付一次降档的
// 代价。没给它加跨适配器的记忆——那需要一把能认出"同一把 Key"的槽位 id，而 FOFA
// 现在没有。
func (f *FofaAdapter) rememberFieldsDegraded(failedTier int) (int, bool) {
	f.fieldsMu.Lock()
	defer f.fieldsMu.Unlock()
	next := failedTier + 1
	if next >= len(fofaFieldTiers) {
		return failedTier, false
	}
	if next > f.fieldsTier {
		f.fieldsTier = next
	}
	return f.fieldsTier, true
}

// fofaFieldPermissionDenied 判断这次失败是不是 FOFA 在业务响应里说的字段权限问题。
//
// 只认业务响应（HTTP 200 + {"error":true,"errmsg":...}，也就是 BusinessFailure
// 的 Status == 0 那一种）。HTTP 403 说的是"这把 Key 根本不能调用"：换字段集救不了
// 它，重发一次只是把同一个失败再撞一遍，还会让池子以为多试了一次。
//
// classifyBusinessMessage 已经认「没有权限 / 无权限 / 权限不足」，但 820001 也会
// 单独出现、不带中文说明，所以错误码要单独认一次。
func fofaFieldPermissionDenied(err error) bool {
	var credErr *CredentialError
	if !errors.As(err, &credErr) {
		return false
	}
	if credErr.Status != 0 {
		return false
	}
	return credErr.Kind == FailureForbidden || strings.Contains(credErr.Message, "820001")
}

// searchWithAPIKey 使用 API Key 查询
func (f *FofaAdapter) searchWithAPIKey(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	// size 是上游页宽，只能来自 PageSize；MaxAssets 是调用方的总量预算，
	// 只在这里约束一页抓多少，不能替换 PageSize。
	page := opts.EffectivePage()
	pageSize := opts.EffectivePageSize(50, 10000)

	fields, tier := f.activeFields()
	for {
		result, err := f.fofaSearch(ctx, queryBase64, fields, page, pageSize)
		if err == nil {
			return result, nil
		}
		if !fofaFieldPermissionDenied(err) {
			return nil, err
		}
		// 权限错本身就是"这个档位用不了"的证据，与重试成不成功无关，所以先
		// 记住再重试。直到基础档还报字段权限错时，这一档的错误才是结论。
		next, ok := f.rememberFieldsDegraded(tier)
		if !ok {
			return nil, err
		}
		fields, tier = fofaFieldTiers[next], next
	}
}

// fofaSearch 用指定字段表发一次搜索。字段表同时决定请求参数和解析列序，两处
// 必须是同一份。
func (f *FofaAdapter) fofaSearch(ctx context.Context, queryBase64 string, fields []string, page, pageSize int) (*SearchResult, error) {
	var resp struct {
		Error   bool         `json:"error"`
		ErrMsg  string       `json:"errmsg"`
		Size    int          `json:"size"`
		Results [][]fofaCell `json:"results"`
	}

	httpReq := f.client.R().
		SetContext(ctx).
		SetQueryParam("qbase64", queryBase64).
		SetQueryParam("key", f.apiKey).
		SetQueryParam("page", fmt.Sprintf("%d", page)).
		SetQueryParam("size", fmt.Sprintf("%d", pageSize)).
		SetQueryParam("fields", strings.Join(fields, ","))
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

	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return nil, SearchFailure("fofa", httpResp.StatusCode(), "fofa returned non-JSON response: "+SanitizeBody(httpResp.String()), err)
	}

	if resp.Error {
		return nil, BusinessFailure("fofa", resp.ErrMsg)
	}

	result := &SearchResult{
		Assets: f.parseResults(resp.Results, fields),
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

// parseResults 解析结果。fields 是这次请求实际发出的字段表，决定列序。
func (f *FofaAdapter) parseResults(rows [][]fofaCell, fields []string) []*model.Asset {
	assets := make([]*model.Asset, 0, len(rows))
	for _, row := range rows {
		col := fofaColumns(row, fields)
		host := col["host"]

		extra := map[string]interface{}{
			"country": col["country_name"],
			"region":  col["region"],
			"city":    col["city"],
		}
		// 两个指纹列只在全量档存在。降档后上游不发这两列，读出来是空串——空值
		// 不写进 Extra：那会让下游读成"查过了，这台没有指纹"，而实际原因是这把
		// Key 没有权限要这一列。
		if iconHash := col["icon_hash"]; iconHash != "" {
			extra["icon_hash"] = iconHash
		}
		if cert := col["cert"]; cert != "" {
			extra["cert"] = cert
		}
		if body, truncated := truncateAssetBody(col["body"]); body != "" {
			extra["body"] = body
			if truncated {
				extra[ExtraBodyTruncatedKey] = true
			}
		}
		banner, bannerTruncated := truncateAssetBanner(col["header"])
		if banner != "" && bannerTruncated {
			extra[ExtraBannerTruncatedKey] = true
		}

		asset := &model.Asset{
			IP:       col["ip"],
			Port:     parseInt(col["port"]),
			Protocol: col["protocol"],
			// host 列是裸主机名（如 "example.org" 这种），所以进
			// Host 而不是 URL：塞进 URL 的话 url.Parse 认不出主机名，
			// processor.recordHostEvidence 又只认 Host，FOFA 报的主机名会整批
			// 从主机证据里消失。URL 留空——FOFA 不发 URL，不替它编。
			Host:    host,
			Title:   col["title"],
			Server:  col["server"],
			Header:  col["header"],
			Source:  "fofa",
			Sources: []string{"fofa"},
			Banner:  banner,
			Extra:   extra,
		}
		// v1 会丢掉 IP 为空的行（fofa.go:525）：一行的第一列就是 ip，空 ip 的
		// 资产没法验证也没法归属，留在结果里只会污染下游统计。
		if strings.TrimSpace(asset.IP) == "" {
			continue
		}

		if asset.Port == 0 {
			asset.Port = extractPortFromHost(host)
		}

		assets = append(assets, asset)
	}
	return assets
}

// fofaCell 是 FOFA results 里的一个单元格，保留上游发的原始 JSON 而不是先转成
// string。原因见 fofaCellText。
type fofaCell = json.RawMessage

// fofaColumns 把一行按 fields 的列序折成"字段名 → 文本"。上游少给几列时
// 对应的键直接不存在，读出来就是空字符串——一列缺失退化成几个空字段，而不是
// 整行消失或整列错位。
func fofaColumns(row []fofaCell, fields []string) map[string]string {
	out := make(map[string]string, len(fields))
	for i, name := range fields {
		if i >= len(row) {
			break
		}
		out[name] = fofaCellText(row[i])
	}
	return out
}

// fofaCellText 把单个单元格转成字符串：字符串去引号，数字按最短形式，
// 布尔与 null 各有明确写法，其余退回 fmt。与 v1 的 setNum/setStr 同一意图——
// 两种形状都要能读，而不是猜一种是唯一形状。
func fofaCellText(raw fofaCell) string {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return strconv.FormatBool(b)
	}
	return text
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
		SetQueryParam("key", f.apiKey)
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

	if err := json.Unmarshal(httpResp.Body(), &resp); err != nil {
		return nil, SearchFailure("fofa", httpResp.StatusCode(), "fofa returned non-JSON quota response: "+SanitizeBody(httpResp.String()), err)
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

// Helper functions
func parseInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// extractPortFromHost 从 FOFA 的 host 列里取端口。该列有时写成 "host:port"，
// 而它是裸主机名不是 URL，url.Parse 对它只会得到一条 path、Port() 返回空，
// 所以这里自己切。
func extractPortFromHost(host string) int {
	host = strings.TrimSpace(host)
	if host == "" {
		return 0
	}
	if strings.HasPrefix(host, "[") {
		end := strings.LastIndex(host, "]")
		if end > 0 && end+2 < len(host) && host[end+1] == ':' {
			return parseInt(host[end+2:])
		}
		return 0
	}
	colon := strings.LastIndex(host, ":")
	if colon <= 0 || strings.Contains(host[:colon], ":") {
		return 0
	}
	return parseInt(host[colon+1:])
}
