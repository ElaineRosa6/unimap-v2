// Package github 提供 GitHub 搜索 API 的三条通道：代码搜索（必须鉴权）、提交搜索，
// 以及仓库/用户/issue 搜索（可匿名）。
//
// 它只调 api.github.com，不抓 github.com/search 网页，也不使用任何浏览器 session
// 或 Cookie：那条路要往请求里塞登录态，本项目明令禁止。
//
// 配额按账号算：同一个账号的第二把 token 不会带来第二份额度。所以这里是"换账号"
// 而不是"换 Key"——轮换只在下一把 token 属于不同账号、或当前这把被上游判为无效时
// 发生；限流时不写死 sleep，而是读 /rate_limit 与响应头，把 reset 时间交回调用方。
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

const (
	// DefaultBaseURL 是 GitHub REST API 的地址。
	DefaultBaseURL = "https://api.github.com"
	// MaxResultsPerPage 是搜索端点的页宽上限。
	MaxResultsPerPage = 100
	// MaxSearchResults 是搜索端点能翻到的总条数上限（上游写死 1000）。
	MaxSearchResults = 1000
	// textMatchAccept 让代码搜索与提交搜索的响应里带上匹配片段。
	textMatchAccept = "application/vnd.github.text-match+json"
	// maxErrorBody 是错误分类时读入的响应体上限：分类只需要状态码与前几百字节，
	// 读全文既没必要，也容易把上游内容带进错误信息。
)

// Token 是一把 GitHub 凭据。Account 是判断"换一把 token 到底有没有用"的依据：
// 同账号的两把 token 共享配额，换过去只会再撞一次限流。
type Token struct {
	ID      string
	Value   string
	Account string
}

// Config 是客户端配置。零值可用：地址回落默认值，超时 30 秒。
type Config struct {
	// Enabled 是配置里的开关。装配方据此决定要不要注册工具：与 ICP、企业查询
	// 同理，没配置就不该在工具列表里出现一个必然报错的假选项。
	Enabled bool
	BaseURL string
	Timeout time.Duration
	// UserAgent 标识调用方；GitHub 要求带 User-Agent。
	UserAgent string
	// MaxAttempts 限制一次逻辑查询最多用几把凭据，缺省等于凭据数量。
	MaxAttempts int
}

// CredentialState 是一把 token 的本地状态。字段与 engine/pool 的同名类型对齐，
// 自检与调用方不必为这个集成再学一套词。
type CredentialState struct {
	ID         string
	Usable     bool
	Kind       engine.CredentialFailureKind
	Reason     string
	RetryAfter time.Time
}

type tokenState struct {
	rejected      bool
	kind          engine.CredentialFailureKind
	reason        string
	retryAfter    time.Time
	rateLimitedAt time.Time
}

// Client 是 GitHub 搜索客户端。它不发任何请求直到有 Search/RateLimit 调用。
type Client struct {
	enabled     bool
	baseURL     string
	userAgent   string
	maxAttempts int
	httpClient  *http.Client
	tokens      []Token

	mu     sync.Mutex
	states map[string]*tokenState
	now    func() time.Time
}

// NewClient 建客户端；baseURL 为空时用 DefaultBaseURL。
func NewClient(cfg Config, tokens []Token) *Client {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	userAgent := strings.TrimSpace(cfg.UserAgent)
	if userAgent == "" {
		userAgent = "unimap-v2"
	}
	filtered := make([]Token, 0, len(tokens))
	for _, token := range tokens {
		if strings.TrimSpace(token.Value) == "" {
			continue
		}
		filtered = append(filtered, token)
	}
	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = len(filtered)
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	return &Client{
		enabled:     cfg.Enabled,
		baseURL:     baseURL,
		userAgent:   userAgent,
		maxAttempts: maxAttempts,
		httpClient:  &http.Client{Timeout: timeout},
		tokens:      filtered,
		states:      make(map[string]*tokenState, len(filtered)),
		now:         time.Now,
	}
}

// HasCredentials 报告有没有配 token。代码搜索没有 token 就必然 401。
func (c *Client) HasCredentials() bool {
	return c != nil && len(c.tokens) > 0
}

// IsEnabled 报告配置里的 github.enabled。它是"要不要对外提供这两个工具"的依据，
// 与"有没有凭据"是两件事：没有凭据也能匿名搜四条通道。
func (c *Client) IsEnabled() bool {
	return c != nil && c.enabled
}

// TokenIDs 按配置顺序返回凭据槽位 id。id 不是密钥，可以出现在报告里。
func (c *Client) TokenIDs() []string {
	if c == nil {
		return nil
	}
	ids := make([]string, 0, len(c.tokens))
	for _, token := range c.tokens {
		ids = append(ids, token.ID)
	}
	return ids
}

// CredentialStates 返回每把 token 的本地状态，供自检直接消费。
func (c *Client) CredentialStates() []CredentialState {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	states := make([]CredentialState, 0, len(c.tokens))
	for _, token := range c.tokens {
		state := c.states[token.ID]
		if state == nil {
			states = append(states, CredentialState{ID: token.ID, Usable: true, Reason: "可用（还没有用真实请求验证过）"})
			continue
		}
		if state.rejected {
			states = append(states, CredentialState{ID: token.ID, Usable: false, Kind: state.kind, Reason: state.reason})
			continue
		}
		if state.retryAfter.After(now) {
			states = append(states, CredentialState{ID: token.ID, Usable: false, Kind: state.kind, Reason: state.reason, RetryAfter: state.retryAfter})
			continue
		}
		reason := "可用（还没有用真实请求验证过）"
		if !state.rateLimitedAt.IsZero() {
			// 冷却已经过去：这只是一条历史记录，不代表现在还不可用。
			reason = "可用；上次限流发生在 " + state.rateLimitedAt.Format(time.RFC3339) + "，reset 之后恢复"
		}
		states = append(states, CredentialState{ID: token.ID, Usable: true, Reason: reason})
	}
	return states
}

// SetHTTPClientForTest 允许测试替换底层客户端（假上游）。它不导出到生产路径。
func (c *Client) SetHTTPClientForTest(client *http.Client) {
	if c == nil || client == nil {
		return
	}
	c.httpClient = client
}

// ---------------------------------------------------------------- 请求

type rawResponse struct {
	status     int
	header     http.Header
	body       []byte
	credential string
}

// do 发一次请求。token 为 nil 表示匿名：只有非代码搜索通道允许。
func (c *Client) do(ctx context.Context, path string, params url.Values, token *Token, accept string) (rawResponse, error) {
	endpoint := c.baseURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return rawResponse{}, fmt.Errorf("build github request: %w", err)
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", c.userAgent)
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != nil {
		request.Header.Set("Authorization", "Bearer "+token.Value)
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return rawResponse{}, err
	}
	defer response.Body.Close()

	limit := io.LimitReader(response.Body, 8*1024*1024)
	body, err := io.ReadAll(limit)
	if err != nil {
		return rawResponse{}, fmt.Errorf("read github response: %w", err)
	}
	credential := ""
	if token != nil {
		credential = token.ID
	}
	return rawResponse{status: response.StatusCode, header: response.Header, body: body, credential: credential}, nil
}

// outcomeFor 把一次响应翻成本包的 outcome 词汇。它只读状态码、限流响应头与错误体
// 里的短消息，绝不把命中内容带进结论：私库命中的路径与片段不进日志、也不进错误。
func (c *Client) outcomeFor(response rawResponse) (Outcome, engine.CredentialFailureKind, string, time.Time) {
	now := c.now()
	rateLimited := false
	var reset time.Time
	if response.status == http.StatusForbidden || response.status == http.StatusTooManyRequests {
		rateLimited, reset = rateLimitExceeded(response.status, response.header, now)
	}
	switch {
	case response.status == http.StatusUnauthorized:
		return OutcomeAuthRequired, engine.FailureInvalidCredential,
			"GitHub rejected this token (HTTP 401): the token is invalid, expired or revoked. Try another account's token.", time.Time{}
	case rateLimited:
		return OutcomeRateLimited, engine.FailureRateLimited,
			fmt.Sprintf("GitHub is rate limiting this account (HTTP %d). Quota is counted per account, so another token from the same account does not help; wait until %s or use a token from another account. An empty result here would be wrong - the query was never answered.",
				response.status, reset.Format(time.RFC3339)), reset
	case response.status == http.StatusForbidden:
		return OutcomeForbidden, engine.FailureForbidden,
			fmt.Sprintf("GitHub refused this call (HTTP 403): %s", apiMessage(response.body)), time.Time{}
	case response.status == http.StatusNotFound:
		return OutcomeUpstreamError, engine.FailureUpstream,
			"GitHub returned 404 for " + apiMessage(response.body) + " (the endpoint may not exist for this resource)", time.Time{}
	case response.status >= 500:
		return OutcomeUpstreamError, engine.FailureUpstream,
			fmt.Sprintf("GitHub returned HTTP %d: %s", response.status, apiMessage(response.body)), time.Time{}
	case response.status >= 400:
		return OutcomeUpstreamError, engine.FailureUpstream,
			fmt.Sprintf("GitHub returned HTTP %d: %s", response.status, apiMessage(response.body)), time.Time{}
	default:
		return OutcomeSucceeded, "", "", time.Time{}
	}
}

// apiMessage 取出错误体里的 message 字段并截断。它只回上游自己写的短消息，
// 不回 body 原文——错误体里也可能夹带仓库内容。
func apiMessage(body []byte) string {
	if len(body) == 0 {
		return "no message"
	}
	var payload struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err == nil && strings.TrimSpace(payload.Message) != "" {
		return truncate(payload.Message, 200)
	}
	return "no message"
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}

// rateLimitExceeded 判断这次响应是不是"额度用尽"。GitHub 在 403/429 上用
// X-RateLimit-Remaining: 0 表达，二级限流还会给 Retry-After。
func rateLimitExceeded(status int, header http.Header, now time.Time) (bool, time.Time) {
	if header == nil {
		return status == http.StatusTooManyRequests, time.Time{}
	}
	remaining := strings.TrimSpace(header.Get("X-RateLimit-Remaining"))
	if retryAfter := strings.TrimSpace(header.Get("Retry-After")); retryAfter != "" {
		if seconds, err := strconv.Atoi(retryAfter); err == nil {
			return true, now.Add(time.Duration(seconds) * time.Second)
		}
		if retryTime, err := http.ParseTime(retryAfter); err == nil {
			return true, retryTime
		}
		return true, time.Time{}
	}
	if status == http.StatusTooManyRequests {
		if reset := strings.TrimSpace(header.Get("X-RateLimit-Reset")); reset != "" {
			if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
				return true, time.Unix(seconds, 0)
			}
		}
		return true, time.Time{}
	}
	if remaining != "0" {
		return false, time.Time{}
	}
	if reset := strings.TrimSpace(header.Get("X-RateLimit-Reset")); reset != "" {
		if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
			return true, time.Unix(seconds, 0)
		}
	}
	return true, time.Time{}
}

// noteFailure 把一次失败记到对应凭据上。没有凭据的调用（匿名）不记。
func (c *Client) noteFailure(credentialID string, kind engine.CredentialFailureKind, reason string, retryAfter time.Time) {
	if credentialID == "" || kind == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.states[credentialID]
	if state == nil {
		state = &tokenState{}
		c.states[credentialID] = state
	}
	switch kind {
	case engine.FailureInvalidCredential:
		// 上游明确否定了这把 token：它不会自己好起来，别再用。
		state.rejected = true
		state.kind = kind
		state.reason = reason
	case engine.FailureRateLimited:
		if !retryAfter.IsZero() {
			state.retryAfter = retryAfter
		}
		state.kind = kind
		state.reason = reason
		state.rateLimitedAt = c.now()
	default:
		// 上游故障或网络问题说明不了凭据的问题，不记状态。
	}
}

func (c *Client) isTokenBlocked(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.states[id]
	if state == nil {
		return false
	}
	if state.rejected {
		return true
	}
	return state.retryAfter.After(c.now())
}

// candidates 给出这次尝试要用的凭据序列。代码搜索必须有 token；其余通道在没有
// token 时用匿名（一个 nil 元素）。已经确认失效或还在冷却里的 token 会被跳过。
func (c *Client) candidates(requireToken bool) []*Token {
	if len(c.tokens) == 0 {
		if requireToken {
			return nil
		}
		return []*Token{nil}
	}
	candidates := make([]*Token, 0, len(c.tokens))
	for index := range c.tokens {
		token := &c.tokens[index]
		if c.isTokenBlocked(token.ID) {
			continue
		}
		candidates = append(candidates, token)
	}
	if len(candidates) == 0 {
		return nil
	}
	if len(candidates) > c.maxAttempts {
		candidates = candidates[:c.maxAttempts]
	}
	return candidates
}

// credentialIDOf 返回这次请求实际使用的凭据 id（匿名时为空）。
func credentialIDOf(token *Token) string {
	if token == nil {
		return ""
	}
	return token.ID
}
