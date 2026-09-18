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
	// MaxPageSize 是上游之外自设的上限：一次工具调用不应该把整份备案列表
	// 拖进调用方的上下文。
	MaxPageSize = 100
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

// TypeGroup 是一种类型的结果。某一种类型失败只记在该组的 Error 上，
// 不影响其它类型——八种类型里通常只有一两种能命中。
type TypeGroup struct {
	Type    string   `json:"type"`
	Label   string   `json:"label"`
	Total   int      `json:"total"`
	Results []Record `json:"results"`
	Error   string   `json:"error,omitempty"`
}

// Config 是 ICP 查询配置。
type Config struct {
	Enabled     bool
	BaseURL     string // ICP_Query 服务根地址，如 http://127.0.0.1:16181
	APIKey      string // 上游 auth.enable=true 时使用；默认关闭，可留空
	Timeout     int    // 秒
	DefaultType string // 未指定类型时使用
}

// Client 是 ICP_Query 服务的客户端。
type Client struct {
	config     Config
	baseURL    string
	defaultTyp QueryType
	httpClient *http.Client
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
	}
}

// IsEnabled 表示上游地址已配置且开关打开。
func (c *Client) IsEnabled() bool {
	return c.config.Enabled && c.baseURL != ""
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
	Search   string      `json:"search"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
	Total    int         `json:"total"`
	Groups   []TypeGroup `json:"groups"`
}

// Search 校验参数、归一化分页并并发查询各类型。types 为空时查询默认类型。
func (c *Client) Search(ctx context.Context, keyword string, types []string, page, pageSize int) (*SearchResult, error) {
	groups, err := c.searchTypes(ctx, keyword, types, page, pageSize)
	if err != nil {
		return nil, err
	}

	page, pageSize = normalizePaging(page, pageSize)
	total := 0
	for _, group := range groups {
		total += group.Total
	}
	return &SearchResult{
		Search:   strings.TrimSpace(keyword),
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		Groups:   groups,
	}, nil
}

// searchTypes 并发查询多个类型，返回结果按 types 入参顺序排列。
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
	page, pageSize = normalizePaging(page, pageSize)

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
					Results: []Record{},
					Error:   err.Error(),
				}
				return
			}
			if records == nil {
				records = []Record{}
			}
			groups[index] = TypeGroup{
				Type:    string(name),
				Label:   TypeLabel(name),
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

func normalizePaging(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = DefaultPageSize
	}
	if pageSize > MaxPageSize {
		pageSize = MaxPageSize
	}
	return page, pageSize
}

func (c *Client) searchOne(ctx context.Context, keyword string, queryType QueryType, page, pageSize int) ([]Record, int, error) {
	endpoint, err := url.Parse(fmt.Sprintf("%s/query/%s", c.baseURL, queryType))
	if err != nil {
		return nil, 0, fmt.Errorf("invalid ICP base_url %q: %w", c.baseURL, err)
	}
	query := endpoint.Query()
	query.Set("search", keyword)
	query.Set("pageNum", fmt.Sprintf("%d", page))
	query.Set("pageSize", fmt.Sprintf("%d", pageSize))
	endpoint.RawQuery = query.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build ICP request failed: %w", err)
	}
	if c.config.APIKey != "" {
		request.Header.Set("X-ICP-API-Key", c.config.APIKey)
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("ICP query request failed: %w", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("read ICP response failed: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("ICP API returned HTTP %d: %s", response.StatusCode, errorSnippet(string(body)))
	}

	var payload searchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, 0, fmt.Errorf("decode ICP response failed: %w", err)
	}
	if payload.Code != http.StatusOK {
		return nil, 0, fmt.Errorf("ICP API error (code %d): %s", payload.Code, errorSnippet(payload.errorText(string(body))))
	}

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
