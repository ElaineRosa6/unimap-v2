// Package icp 查询工信部 ICP 备案数据。
//
// 上游是独立的 ICP_Query 服务：它要逆向工信部政务服务平台并解滑块验证码，所以
// 作为单独进程运行。本包只实现它的 HTTP 协议：
//
//	GET {base_url}/query/{type}?search=<关键词>&pageNum=<页>&pageSize=<每页>
//	→ {"code":200,"params":{"list":[...],"total":N}}
//
// 关键词可以是域名、单位名称或备案号，八种类型分备案与违法违规两类。
package icp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ElaineRosa6/unimap-v2/internal/health"
)

const (
	// DefaultPageSize 与上游默认值一致。
	DefaultPageSize = 20
	// MaxPageSize 是本适配器的单页上限。上游当前实测的单页上限是 40：超过就整页
	// 取不到，所以把旧的 41–100 输入 clamp 到 40，而不是放大成 400。这是"当前
	// 观察到的兼容上限"（依据 TestSearchCapsPageSize 与 docs/archive/GAP_ANALYSIS_20260918.md），
	// 不是"ICP 接口永远限制 40"。
	MaxPageSize = 40
	// MaxKeywordLength 沿用 v1 在 HTTP 层的限制。
	MaxKeywordLength = 256
	// errorSnippetLimit 限制错误信息里回显的上游响应长度。
	errorSnippetLimit = 200
	defaultTimeoutSec = 30
)

// ErrNotConfigured 表示 ICP 查询没有配置，调用方应据此提示配置而不是重试。
var ErrNotConfigured = errors.New("ICP query is not enabled: set icp.enabled and icp.base_url")

// InvalidInputError 表示参数本身有问题（关键词为空或过长、类型名不存在）。
// 它与上游故障是两回事：前者调用方改一下就能成功，后者要等上游恢复。
type InvalidInputError struct {
	Reason string
}

func (e *InvalidInputError) Error() string {
	return e.Reason
}

func invalidInput(format string, args ...interface{}) error {
	return &InvalidInputError{Reason: fmt.Sprintf(format, args...)}
}

// QueryType 是备案查询的类型，八个取值由上游定义。
type QueryType string

const (
	TypeWeb        QueryType = "web"   // 网站备案
	TypeApp        QueryType = "app"   // APP 备案
	TypeMiniApp    QueryType = "mapp"  // 小程序备案
	TypeQuickApp   QueryType = "kapp"  // 快应用备案
	TypeBlackWeb   QueryType = "bweb"  // 违法违规网站
	TypeBlackApp   QueryType = "bapp"  // 违法违规 APP
	TypeBlackMini  QueryType = "bmapp" // 违法违规小程序
	TypeBlackQuick QueryType = "bkapp" // 违法违规快应用
)

var typeLabels = map[QueryType]string{
	TypeWeb:        "网站备案",
	TypeApp:        "APP备案",
	TypeMiniApp:    "小程序备案",
	TypeQuickApp:   "快应用备案",
	TypeBlackWeb:   "违法违规网站",
	TypeBlackApp:   "违法违规APP",
	TypeBlackMini:  "违法违规小程序",
	TypeBlackQuick: "违法违规快应用",
}

// AllTypes 按上游文档顺序返回全部类型。
func AllTypes() []QueryType {
	return []QueryType{TypeWeb, TypeApp, TypeMiniApp, TypeQuickApp, TypeBlackWeb, TypeBlackApp, TypeBlackMini, TypeBlackQuick}
}

// TypeLabel 返回类型的中文说明。
func TypeLabel(t QueryType) string {
	if label, ok := typeLabels[t]; ok {
		return label
	}
	return string(t)
}

// ParseType 校验并归一化类型名。未知类型在这里就报错，不必等上游回
// "不是支持的查询类型"。
func ParseType(raw string) (QueryType, error) {
	t := QueryType(strings.ToLower(strings.TrimSpace(raw)))
	if _, ok := typeLabels[t]; !ok {
		return "", invalidInput("invalid ICP query type %q: valid types are %s", raw, strings.Join(typeNames(), ", "))
	}
	return t, nil
}

func typeNames() []string {
	types := AllTypes()
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = string(t)
	}
	return names
}

// Record 是一条备案记录。字段名沿用上游的 JSON 键，便于和上游文档对照；
// 不同类型返回的字段不同——网站有 domain，APP/小程序/快应用只有 serviceName
// ——所以每个字段都可能为空。上游的行号字段（mainId/detailId/domainId/
// serviceId/dataId）不在这里保留：v2 不持久化备案记录，没有消费者。
type Record struct {
	Domain           string          `json:"domain,omitempty"`
	ServiceName      string          `json:"serviceName,omitempty"`
	ServiceType      json.RawMessage `json:"serviceType,omitempty"`
	Licence          string          `json:"licence,omitempty"`
	ServiceLicence   string          `json:"serviceLicence,omitempty"`
	MainLicence      string          `json:"mainLicence,omitempty"`
	UnitName         string          `json:"unitName,omitempty"`
	NatureName       string          `json:"natureName,omitempty"`
	CityName         string          `json:"cityName,omitempty"`
	ContentTypeName  string          `json:"contentTypeName,omitempty"`
	LimitAccess      string          `json:"limitAccess,omitempty"`
	UpdateRecord     string          `json:"updateRecord,omitempty"`
	UpdateRecordTime string          `json:"updateRecordTime,omitempty"`
}

// GroupOutcome 描述一种类型的结果有多可信。只给一句 error 文案不足以让调用方
// 区分"上游限流"与"确实没有备案"，所以可信度单独成为一个可判定字段。
type GroupOutcome string

const (
	// OutcomeOK：上游返回了记录。
	OutcomeOK GroupOutcome = "ok"
	// OutcomeEmptyUnverified：上游用成功响应返回了零条记录。实测材料
	// （docs/archive/GAP_ANALYSIS_20260918.md）记录限流/验证码失败也可能落成 200 空列表，
	// 客户端拿到响应后无法区分，因此不得据此断言"没有备案"。
	OutcomeEmptyUnverified GroupOutcome = "empty_unverified"
	// OutcomeRateLimited：上游限流或拦截，查询没有被真正执行——HTTP 429，或上游
	// 文案指向调用过频、验证码失败。
	OutcomeRateLimited GroupOutcome = "rate_limited"
	// OutcomeTimeout：上游或客户端超时。
	OutcomeTimeout GroupOutcome = "timeout"
	// OutcomeCanceled：调用方取消。
	OutcomeCanceled GroupOutcome = "canceled"
	// OutcomeUpstreamError：其它上游或协议错误。
	OutcomeUpstreamError GroupOutcome = "upstream_error"
)

// upstreamError 给上游失败附上机器可读的分类，避免调用方只能靠匹配错误文案
// 判断该退避重试，还是该换个关键词。
type upstreamError struct {
	outcome GroupOutcome
	message string
	cause   error
}

func (e *upstreamError) Error() string { return e.message }

// Unwrap 保留原始错误，让调用方仍能用 errors.Is / errors.As 判断底层原因
// （例如 context.DeadlineExceeded）。
func (e *upstreamError) Unwrap() error { return e.cause }

func newUpstreamError(outcome GroupOutcome, format string, args ...interface{}) error {
	return &upstreamError{outcome: outcome, message: fmt.Sprintf(format, args...)}
}

// wrapUpstreamError 与 newUpstreamError 相同，但保留 cause 供 errors.Is 使用。
func wrapUpstreamError(outcome GroupOutcome, cause error, format string, args ...interface{}) error {
	return &upstreamError{outcome: outcome, message: fmt.Sprintf(format, args...), cause: cause}
}

// outcomeOf 取出错误里携带的分类；没有分类的按普通上游错误处理。
func outcomeOf(err error) GroupOutcome {
	var upstream *upstreamError
	if errors.As(err, &upstream) {
		return upstream.outcome
	}
	return OutcomeUpstreamError
}

// rateLimitHints 是上游在限流/拦截时用的文案片段。上游没有稳定的错误码，
// 只能同时看 HTTP 状态与文案；命中就归类为限流，而不是当成普通失败。
var rateLimitHints = []string{"限流", "频繁", "过快", "稍后", "验证码", "too many", "rate limit", "rate-limit", "throttl"}

func isRateLimited(statusCode int, text string) bool {
	if statusCode == http.StatusTooManyRequests {
		return true
	}
	lowered := strings.ToLower(text)
	for _, hint := range rateLimitHints {
		if strings.Contains(lowered, strings.ToLower(hint)) {
			return true
		}
	}
	return false
}

// classifyUpstreamFailure 归类一次非成功响应。
func classifyUpstreamFailure(statusCode int, text string) GroupOutcome {
	if isRateLimited(statusCode, text) {
		return OutcomeRateLimited
	}
	return OutcomeUpstreamError
}

// classifyTransportError 把传输层错误映射成分组状态：调用方取消与超时必须与
// 普通上游错误分开，否则调用方无法判断该重试还是放弃。
func classifyTransportError(ctx context.Context, err error) GroupOutcome {
	if errors.Is(ctx.Err(), context.Canceled) {
		return OutcomeCanceled
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return OutcomeTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return OutcomeTimeout
	}
	return OutcomeUpstreamError
}

// TypeGroup 是一种类型的结果。某一种类型失败只记在该组的 Error 上，
// 不影响其它类型——八种类型里通常只有一两种能命中。Outcome 让调用方不看
// 错误文案也能判断这一组结果是否可信。
type TypeGroup struct {
	Type    string       `json:"type"`
	Label   string       `json:"label"`
	Outcome GroupOutcome `json:"outcome"`
	Total   int          `json:"total"`
	Results []Record     `json:"results"`
	Error   string       `json:"error,omitempty"`
}

// Config 是 ICP 查询配置。
type Config struct {
	Enabled     bool
	BaseURL     string // ICP_Query 服务根地址，如 http://127.0.0.1:16181
	APIKey      string // 上游 auth.enable=true 时使用；默认关闭，可留空
	Timeout     int    // 秒
	DefaultType string // 未指定类型时使用
	// MaxConcurrent 是同时发往上游的请求数，<=0 时用 DefaultMaxConcurrent。
	// 默认串行：并发请求正是上游限流的诱因，而限流表现为无法区分的空结果。
	MaxConcurrent int
	// MinIntervalMS 是两次上游请求之间的最小间隔（毫秒），<=0 时用
	// DefaultMinInterval。它按客户端共享，不是每个请求各自计时。
	MinIntervalMS int
	// MaxPerMinute 是滑动窗口内允许发往上游的请求数上限，<=0 时用
	// DefaultMaxPerMinute（20）。最小间隔管"两次之间隔多久"，这一项管"一分钟
	// 一共打几次"：枚举一个主体的备案列表可能上百次请求，只靠间隔挡不住。
	MaxPerMinute int
	// MaxBackoffMS 是被上游限流后退避的天花板（毫秒），<=0 时用
	// MaxBackoffInterval（30 秒）。退避从 min_interval_ms 起逐次翻倍，最多到
	// 这里。它可调是因为翻倍会很快超过最小间隔：限流一次后按 1 秒起翻，
	// 三次就到了 8 秒，批量枚举时这个代价直接体现在整轮耗时上。
	MaxBackoffMS int
}

// Client 是 ICP_Query 服务的客户端。
type Client struct {
	config     Config
	baseURL    string
	defaultTyp QueryType
	httpClient *http.Client
	limiter    *limiter
}

// NewClient 创建 ICP 查询客户端。上游没配置时客户端仍然可用，只是
// IsEnabled 为 false，调用方据此决定是否注册技能。
func NewClient(config Config) *Client {
	timeout := time.Duration(config.Timeout) * time.Second
	if timeout <= 0 {
		timeout = defaultTimeoutSec * time.Second
	}

	defaultType := TypeWeb
	if parsed, err := ParseType(config.DefaultType); err == nil {
		defaultType = parsed
	}

	return &Client{
		config:     config,
		baseURL:    strings.TrimRight(strings.TrimSpace(config.BaseURL), "/"),
		defaultTyp: defaultType,
		httpClient: &http.Client{Timeout: timeout},
		limiter:    newLimiter(config.MaxConcurrent, time.Duration(config.MinIntervalMS)*time.Millisecond, config.MaxPerMinute, time.Duration(config.MaxBackoffMS)*time.Millisecond),
	}
}

// IsEnabled 表示上游地址已配置且开关打开。
func (c *Client) IsEnabled() bool {
	return c.config.Enabled && c.baseURL != ""
}

// UpstreamDepartures 返回这个客户端最近发往上游的请求时刻（按时间升序，最多速率
// 上限那么多条）。它就是"一分钟不超过 20 次"这条承诺的账本：真机验收与排查用它
// 核对实际节奏，而不是靠自报的配置值。
func (c *Client) UpstreamDepartures() []time.Time {
	if c == nil || c.limiter == nil {
		return nil
	}
	return c.limiter.departuresSnapshot()
}

// Status 报告 ICP 组件的本地就绪情况。
//
// 它只做本地判断，不向上游发任何请求：探测一次 ICP_Query 就是一次真实备案
// 查询，健康检查不做这件事。因此"配置完整"只能得出 StateUnverified——远端
// 是否可用要由真实调用给出证据。
func (c *Client) Status() health.Component {
	if c == nil {
		return health.Component{State: health.StateError, Detail: "icp client is not initialized"}
	}
	if !c.config.Enabled {
		return health.Component{
			State:  health.StateDisabled,
			Detail: "icp.enabled is false",
		}
	}

	raw := strings.TrimSpace(c.config.BaseURL)
	if raw == "" {
		return health.Component{
			State:  health.StateMissingDependency,
			Detail: "icp.enabled is true but icp.base_url is empty",
		}
	}

	parsed, err := url.Parse(c.baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return health.Component{
			State:  health.StateError,
			Detail: fmt.Sprintf("icp.base_url %q is not a valid http(s) URL", raw),
		}
	}

	return health.Component{
		State:  health.StateUnverified,
		Detail: "configured for " + c.baseURL + "; upstream not probed (a probe would issue a real filing query)",
	}
}

// DefaultType 返回未指定类型时使用的类型。
func (c *Client) DefaultType() QueryType {
	return c.defaultTyp
}

// SearchResult 是一次查询的完整结果。技能与 HTTP 接口都返回它，
// 避免两处各自拼同一个响应。
type SearchResult struct {
	Search string `json:"search"`
	Page   int    `json:"page"`
	// PageSize 是本次实际生效的每页条数：调用方翻页时必须沿用它，不能用
	// 自己原本请求的值，否则跨页会出现重叠或漏页。
	PageSize int `json:"page_size"`
	// RequestedPageSize 是调用方请求的每页条数（补默认值后、clamp 前）。
	RequestedPageSize int `json:"requested_page_size"`
	// PageSizeNote 说明实际 page_size 与请求值不同的原因，一致时省略。
	PageSizeNote string      `json:"page_size_note,omitempty"`
	Total        int         `json:"total"`
	Groups       []TypeGroup `json:"groups"`
}

// Search 校验参数、归一化分页并并发查询各类型。types 为空时查询默认类型。
//
// 翻页的证据链：同一次枚举的每一页必须带同一个 page_size，下一页用上一次
// 返回的 page_size 请求。上游返回的成功空页不代表枚举结束——它可能是限流
// 被吞掉的结果，此时该分组的 outcome 是 empty_unverified，调用方必须停下
// 核对，而不是把已收到的部分当成全部。
func (c *Client) Search(ctx context.Context, keyword string, types []string, page, pageSize int) (*SearchResult, error) {
	page, effectivePageSize, requestedPageSize := normalizePaging(page, pageSize)
	groups, err := c.searchTypes(ctx, keyword, types, page, effectivePageSize)
	if err != nil {
		return nil, err
	}

	total := 0
	for _, group := range groups {
		total += group.Total
	}
	result := &SearchResult{
		Search:            strings.TrimSpace(keyword),
		Page:              page,
		PageSize:          effectivePageSize,
		RequestedPageSize: requestedPageSize,
		Total:             total,
		Groups:            groups,
	}
	if requestedPageSize != effectivePageSize {
		result.PageSizeNote = fmt.Sprintf("requested page_size %d exceeds this adapter's ceiling of %d; used %d", requestedPageSize, MaxPageSize, effectivePageSize)
	}
	return result, nil
}

// searchTypes 并发查询多个类型，返回结果按 types 入参顺序排列。
// page/pageSize 由 Search 归一化后传入：同一次调用里所有类型共用同一个有效
// page_size，翻页时才不会出现某一类型用了别的页宽。
func (c *Client) searchTypes(ctx context.Context, keyword string, types []string, page, pageSize int) ([]TypeGroup, error) {
	if !c.IsEnabled() {
		return nil, ErrNotConfigured
	}

	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, invalidInput("search keyword is required: pass a domain, company name or filing licence number")
	}
	if utf8.RuneCountInString(keyword) > MaxKeywordLength {
		return nil, invalidInput("search keyword must be %d characters or fewer", MaxKeywordLength)
	}

	queryTypes, err := c.resolveTypes(types)
	if err != nil {
		return nil, err
	}

	groups := make([]TypeGroup, len(queryTypes))
	var wg sync.WaitGroup
	for i, queryType := range queryTypes {
		wg.Add(1)
		go func(index int, name QueryType) {
			defer wg.Done()
			records, total, err := c.searchOne(ctx, keyword, name, page, pageSize)
			if err != nil {
				groups[index] = TypeGroup{
					Type:    string(name),
					Label:   TypeLabel(name),
					Outcome: outcomeOf(err),
					Results: []Record{},
					Error:   err.Error(),
				}
				return
			}
			if records == nil {
				records = []Record{}
			}
			// 成功但零条记录不能当成"确认没有备案"：上游限流/验证码失败同样会
			// 落成 200 空列表，客户端拿到响应后无从区分。
			outcome := OutcomeOK
			if len(records) == 0 {
				outcome = OutcomeEmptyUnverified
			}
			groups[index] = TypeGroup{
				Type:    string(name),
				Label:   TypeLabel(name),
				Outcome: outcome,
				Total:   total,
				Results: records,
			}
		}(i, queryType)
	}
	wg.Wait()
	return groups, nil
}

func (c *Client) resolveTypes(raw []string) ([]QueryType, error) {
	if len(raw) == 0 {
		return []QueryType{c.defaultTyp}, nil
	}

	types := make([]QueryType, 0, len(raw))
	seen := make(map[QueryType]bool, len(raw))
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			continue
		}
		queryType, err := ParseType(item)
		if err != nil {
			return nil, err
		}
		if seen[queryType] {
			continue
		}
		seen[queryType] = true
		types = append(types, queryType)
	}
	if len(types) == 0 {
		return []QueryType{c.defaultTyp}, nil
	}
	return types, nil
}

// normalizePaging 把请求分页收敛到有效范围，并保留调用方请求的每页条数，
// 好让返回结果如实说明是否做过 clamp。
func normalizePaging(page, pageSize int) (pageOut, pageSizeOut, requested int) {
	if page <= 0 {
		page = 1
	}
	requested = pageSize
	if requested <= 0 {
		requested = DefaultPageSize
	}
	pageSize = requested
	if pageSize > MaxPageSize {
		pageSize = MaxPageSize
	}
	return page, pageSize, requested
}

func (c *Client) searchOne(ctx context.Context, keyword string, queryType QueryType, page, pageSize int) ([]Record, int, error) {
	// 每一次上游请求都先过客户端共享的限流器：并发上限 + 最小间隔。等待期间
	// 调用方取消或超时立即返回，不占用并发槽位。
	release, err := c.limiter.begin(ctx)
	if err != nil {
		return nil, 0, wrapUpstreamError(classifyTransportError(ctx, err), err,
			"ICP %s query did not start while waiting for the shared upstream limiter: %v", queryType, err)
	}
	defer release()

	endpoint, err := url.Parse(fmt.Sprintf("%s/query/%s", c.baseURL, queryType))
	if err != nil {
		return nil, 0, wrapUpstreamError(OutcomeUpstreamError, err, "invalid ICP base_url %q: %v", c.baseURL, err)
	}
	query := endpoint.Query()
	query.Set("search", keyword)
	query.Set("pageNum", fmt.Sprintf("%d", page))
	query.Set("pageSize", fmt.Sprintf("%d", pageSize))
	endpoint.RawQuery = query.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, 0, wrapUpstreamError(OutcomeUpstreamError, err, "build ICP request failed: %v", err)
	}
	if c.config.APIKey != "" {
		request.Header.Set("X-ICP-API-Key", c.config.APIKey)
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, 0, wrapUpstreamError(classifyTransportError(ctx, err), err, "ICP query request failed: %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, 0, wrapUpstreamError(OutcomeUpstreamError, err, "read ICP response failed: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		text := errorSnippet(string(body))
		outcome := classifyUpstreamFailure(response.StatusCode, text)
		c.observeUpstream(outcome)
		return nil, 0, newUpstreamError(outcome, "ICP API returned HTTP %d: %s", response.StatusCode, text)
	}

	var payload searchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, 0, wrapUpstreamError(OutcomeUpstreamError, err, "decode ICP response failed: %v", err)
	}
	if payload.Code != http.StatusOK {
		text := payload.errorText(string(body))
		outcome := classifyUpstreamFailure(http.StatusOK, text)
		c.observeUpstream(outcome)
		return nil, 0, newUpstreamError(outcome, "ICP API error (code %d): %s", payload.Code, errorSnippet(text))
	}

	c.observeUpstream(OutcomeOK)

	// 上游当前返回 {"code":200,"params":{"list":[...],"total":N}}；早期版本把
	// list/total 放在顶层，仍然接受。
	if payload.Params != nil {
		return payload.Params.List, payload.Params.Total, nil
	}
	return payload.List, payload.Total, nil
}

type searchResponse struct {
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Message string `json:"message"`
	Params  *struct {
		List  []Record `json:"list"`
		Total int      `json:"total"`
	} `json:"params"`
	List  []Record `json:"list"`
	Total int      `json:"total"`
}

// errorText 选一个能说明问题的错误文案。上游对不同错误分别用 msg 和 message，
// 验证码失败时还常两个都为空，那就回显响应片段。
func (r searchResponse) errorText(body string) string {
	if msg := strings.TrimSpace(r.Msg); msg != "" {
		return msg
	}
	if msg := strings.TrimSpace(r.Message); msg != "" {
		return msg
	}
	if snippet := strings.TrimSpace(body); snippet != "" {
		return snippet
	}
	return "(empty response)"
}

// errorSnippet 把上游响应压成单行并截断，避免错误信息里塞进整个页面。
func errorSnippet(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "(empty response)"
	}
	if len(s) > errorSnippetLimit {
		s = s[:errorSnippetLimit] + "…"
	}
	return s
}
