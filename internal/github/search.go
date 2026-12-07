package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

// Channel 是 GitHub 搜索的三条通道。端点是 /search/<channel>，代码搜索必须带凭据。
type Channel string

const (
	// ChannelCode 是代码搜索：必须鉴权（匿名返回 401），能看到有权限的私有仓库。
	ChannelCode Channel = "code"
	// ChannelCommits 是提交搜索：可匿名，只覆盖公开资源。
	ChannelCommits Channel = "commits"
	// ChannelRepositories 是仓库搜索：可匿名。
	ChannelRepositories Channel = "repositories"
	// ChannelUsers 是用户搜索：可匿名。
	ChannelUsers Channel = "users"
	// ChannelIssues 是 issue 搜索：可匿名。
	ChannelIssues Channel = "issues"
)

// Channels 按固定顺序返回全部通道，报告与过滤都用它。
func Channels() []Channel {
	return []Channel{ChannelCode, ChannelCommits, ChannelRepositories, ChannelUsers, ChannelIssues}
}

// Valid 报告这个通道名是不是本包认识的。
func (c Channel) Valid() bool {
	for _, known := range Channels() {
		if c == known {
			return true
		}
	}
	return false
}

// RequiresToken 报告这条通道是不是必须带凭据：只有代码搜索是。
func (c Channel) RequiresToken() bool { return c == ChannelCode }

// RequiresSearchTerm 报告这条通道是不是强制"查询里至少有一个检索词"。
// 只有提交搜索是这样：2026-09-20 实测 /search/commits?q=org:github 返回 422
// "Search text is required when searching commits"，而 code/repositories/issues
// 拿同样的纯限定词查询返回 200。校验按通道对齐，别把上游接受的查询挡在本地。
func (c Channel) RequiresSearchTerm() bool { return c == ChannelCommits }

// kind 是结果条目的类别名（单数）。
func (c Channel) kind() string {
	switch c {
	case ChannelCode:
		return "code"
	case ChannelCommits:
		return "commit"
	case ChannelRepositories:
		return "repository"
	case ChannelUsers:
		return "user"
	case ChannelIssues:
		return "issue"
	default:
		return string(c)
	}
}

func (c Channel) endpoint() string { return "/search/" + string(c) }

// sortOptions 是每条通道上游接受的 sort 取值。空表示这条通道不接受 sort 参数：
// 代码搜索就只有"相关性"一种顺序，传 sort 会被上游拒绝。
var sortOptions = map[Channel][]string{
	ChannelCode:         nil,
	ChannelCommits:      {"author-date", "committer-date"},
	ChannelRepositories: {"stars", "forks", "help-wanted-issues", "updated"},
	ChannelUsers:        {"followers", "repositories", "joined"},
	ChannelIssues:       {"comments", "created", "updated", "reactions", "interactions", "reactions-+1", "reactions-1", "reactions-smile", "reactions-thinking_face", "reactions-heart", "reactions-tada"},
}

// AllowedSorts 返回这条通道接受的 sort 取值，给调用方写查询用。
func (c Channel) AllowedSorts() []string { return append([]string(nil), sortOptions[c]...) }

// Outcome 是一次查询的结论。它与本仓库其它上游的 outcome 词汇一致，但把
// "上游确然回答了零条"（empty）与"根本没答上来"（rate_limited / auth_required /
// upstream_error）分开：限流导致的空结果不能当成"确实没有"。
type Outcome string

const (
	// OutcomeSucceeded 表示上游答了，且可能有结果（total 为 0 时也用 empty）。
	OutcomeSucceeded Outcome = "succeeded"
	// OutcomeEmpty 表示上游明确回答了"零条匹配"：这是结论，不是不确定。
	OutcomeEmpty Outcome = "empty"
	// OutcomeAuthRequired 表示这次调用缺凭据，上游根本没有回答。
	OutcomeAuthRequired Outcome = "auth_required"
	// OutcomeRateLimited 表示被限流，结果集不完整或为空都是"不确定"。
	OutcomeRateLimited Outcome = "rate_limited"
	// OutcomeForbidden 表示凭据被认可但这次调用不被允许（403）。
	OutcomeForbidden Outcome = "forbidden"
	// OutcomeUpstreamError 表示上游返回了错误。
	OutcomeUpstreamError Outcome = "upstream_error"
	// OutcomeTimeout 表示请求超时。
	OutcomeTimeout Outcome = "timeout"
	// OutcomeCanceled 表示调用方取消了。
	OutcomeCanceled Outcome = "canceled"
)

// ChannelLimits 是上游写死的限制，跟着每次结果一起返回。它们是"这条线索为什么可能
// 缺"的解释，调用方不该自己去猜。
var ChannelLimits = []string{
	"Code search only looks at the default branch of each repository: code that exists only in another branch or in a tag cannot be found. Reach older code through commit search instead.",
	"Code search only indexes files smaller than 384 KB.",
	"Commit search (channel=commits) needs at least one search term: the upstream answers 422 for a query made only of qualifiers (org:, filename:, path:). Code, repositories, users and issues accept qualifier-only queries; an empty q is rejected on every channel.",
	"One search query exposes at most 1000 results; page deeper than that and the upstream errors out, so narrow the query instead.",
	"Anonymous calls (no token) only see public resources; they are still real answers, just a smaller universe.",
}

// SearchOptions 是一次查询的分页与排序选项。
type SearchOptions struct {
	Page    int
	PerPage int
	Sort    string
	Order   string
}

// Match 是 text-match 片段：上游指出的命中位置与上下文片段。
type Match struct {
	Property string `json:"property"`
	Fragment string `json:"fragment"`
}

// Item 是搜索结果里的一条。
type Item struct {
	Kind       string  `json:"kind"`
	Title      string  `json:"title,omitempty"`
	URL        string  `json:"url,omitempty"`
	Repository string  `json:"repository,omitempty"`
	Path       string  `json:"path,omitempty"`
	SHA        string  `json:"sha,omitempty"`
	Language   string  `json:"language,omitempty"`
	State      string  `json:"state,omitempty"`
	UpdatedAt  string  `json:"updated_at,omitempty"`
	Score      float64 `json:"score,omitempty"`
	// Private 标记这条命中来自有权限查看的非公开仓库。它只出现在返回给调用方的
	// 结果里，不进日志、也不进错误信息。
	Private bool    `json:"private,omitempty"`
	Matches []Match `json:"matches,omitempty"`
	// Extra 只放本地已声明但通用字段放不下的上游字段，不整段照抄响应。
	Extra map[string]any `json:"extra,omitempty"`
}

// Result 是一次搜索的完整结果。
type Result struct {
	Channel string  `json:"channel"`
	Query   string  `json:"query"`
	Outcome Outcome `json:"outcome"`
	// Message 说明这个 outcome 是怎么来的、下一步做什么。它只引用状态码与上游
	// 自己写的短消息，不引用命中内容。
	Message string `json:"message,omitempty"`
	// Total 是上游报告的匹配总数；Outcome 不是 succeeded/empty 时它没有意义。
	Total             int               `json:"total"`
	TotalKnown        bool              `json:"total_known"`
	IncompleteResults bool              `json:"incomplete_results"`
	Items             []Item            `json:"items"`
	Pagination        engine.Pagination `json:"pagination"`
	CredentialID      string            `json:"credential_id,omitempty"`
	// Attempted 是这次尝试过的凭据 id（按顺序）。id 不是密钥。
	Attempted []string       `json:"attempted_credentials,omitempty"`
	RateLimit *RateLimitInfo `json:"rate_limit,omitempty"`
	// Limits 是上游写死的限制，每次都带上。
	Limits []string `json:"limits"`
}

// RateLimitInfo 是响应头里那份额度信息。
type RateLimitInfo struct {
	Resource  string    `json:"resource,omitempty"`
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	Reset     time.Time `json:"reset,omitempty"`
}

// SearchCode 是代码搜索（必须鉴权）。
func (c *Client) SearchCode(ctx context.Context, query string, opts SearchOptions) (Result, error) {
	return c.Search(ctx, ChannelCode, query, opts)
}

// SearchCommits 是提交搜索。
func (c *Client) SearchCommits(ctx context.Context, query string, opts SearchOptions) (Result, error) {
	return c.Search(ctx, ChannelCommits, query, opts)
}

// Search 执行一次搜索。它不返回 error 表示"搜索成功"：限流、缺凭据、上游故障都
// 通过 Result.Outcome 表达，因为"没答上来"本身就是要交回调用方的事实。error 只留
// 给"调用方式不对"（未知通道、查询为空、sort 取值不合法）。
func (c *Client) Search(ctx context.Context, channel Channel, query string, opts SearchOptions) (Result, error) {
	if c == nil {
		return Result{}, errors.New("github client is nil")
	}
	if !channel.Valid() {
		return Result{}, fmt.Errorf("unknown github channel %q: use %s", channel, strings.Join(channelNames(), ", "))
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return Result{}, errors.New("a GitHub search needs a non-empty q: the upstream answers 422 (field q, code missing) for an empty query")
	}
	if channel.RequiresSearchTerm() && !hasSearchTerm(trimmed) {
		return Result{}, fmt.Errorf("channel %s needs at least one search term: the upstream answers 422 \"Search text is required when searching commits\" for a query made only of qualifiers (org:, filename:, path:)", channel)
	}
	sortValue := strings.TrimSpace(opts.Sort)
	if sortValue != "" {
		allowed := channel.AllowedSorts()
		if !contains(allowed, sortValue) {
			return Result{}, fmt.Errorf("channel %s does not accept sort=%q; allowed values: %s (empty means relevance order)", channel, opts.Sort, strings.Join(allowed, ", "))
		}
	}
	order := strings.ToLower(strings.TrimSpace(opts.Order))
	if order != "" && order != "asc" && order != "desc" {
		return Result{}, fmt.Errorf("order must be asc or desc, got %q", opts.Order)
	}

	perPage := opts.PerPage
	if perPage <= 0 {
		perPage = 30
	}
	if perPage > MaxResultsPerPage {
		perPage = MaxResultsPerPage
	}
	page := opts.Page
	if page < 1 {
		page = 1
	}
	maxPage := MaxSearchResults / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	pageClamped := false
	if page > maxPage {
		page = maxPage
		pageClamped = true
	}

	params := url.Values{}
	params.Set("q", trimmed)
	params.Set("per_page", strconv.Itoa(perPage))
	params.Set("page", strconv.Itoa(page))
	if sortValue != "" {
		params.Set("sort", sortValue)
	}
	if order != "" {
		params.Set("order", order)
	}

	result := Result{
		Channel:    string(channel),
		Query:      trimmed,
		Items:      []Item{},
		Limits:     append([]string(nil), ChannelLimits...),
		Attempted:  []string{},
		Pagination: engine.Pagination{Page: page, PageSize: perPage},
	}
	clampMessage := ""
	if pageClamped {
		clampMessage = fmt.Sprintf("page was clamped to %d: GitHub exposes at most %d results per query", page, MaxSearchResults)
	}
	// compose 组装这次调用的说明：页码收敛的说明一直带上，失败文案按需追加。
	// 一次成功的调用不能被"上一次尝试的失败"污染——那是 attempt 的历史，池子与
	// attempted_credentials 已经记着，放进结论里只会让人以为这次没搜到。
	compose := func(parts ...string) string {
		kept := make([]string, 0, len(parts)+1)
		if clampMessage != "" {
			kept = append(kept, clampMessage)
		}
		for _, part := range parts {
			if trimmedPart := strings.TrimSpace(part); trimmedPart != "" {
				kept = append(kept, trimmedPart)
			}
		}
		return strings.Join(kept, "; ")
	}
	result.Message = compose()

	candidates := c.candidates(channel.RequiresToken())
	if len(candidates) == 0 {
		outcome, message, retryAfter := c.exhausted(channel)
		result.Outcome = outcome
		result.Message = compose(message)
		if !retryAfter.IsZero() {
			result.RateLimit = &RateLimitInfo{Reset: retryAfter}
		}
		return result, nil
	}

	accept := "application/vnd.github+json"
	if channel == ChannelCode || channel == ChannelCommits {
		accept = textMatchAccept
	}
	rateLimitedAccounts := make(map[string]bool)
	for index, token := range candidates {
		if token != nil && token.Account != "" && rateLimitedAccounts[token.Account] {
			continue
		}
		response, err := c.do(ctx, channel.endpoint(), params, token, accept)
		result.Attempted = append(result.Attempted, credentialIDOf(token))
		if err != nil {
			result.Outcome, result.Message = transportOutcome(err)
			result.Message = compose(result.Message)
			return result, nil
		}
		result.CredentialID = response.credential
		result.RateLimit = rateLimitFromHeaders(response.header, c.now())

		outcome, kind, message, retryAfter := c.outcomeFor(response)
		if outcome == OutcomeSucceeded {
			if err := result.decode(channel, response.body); err != nil {
				result.Outcome = OutcomeUpstreamError
				result.Message = compose("GitHub answered 200 but the payload could not be read: " + err.Error())
				return result, nil
			}
			result.Outcome = OutcomeSucceeded
			if result.Total == 0 {
				result.Outcome = OutcomeEmpty
			}
			// 这一轮答上来了：把结论文案重置成本轮的（只有页码收敛那一句会留下），
			// 之前失败尝试的文案在 attempted_credentials 与凭据状态里，不在这里。
			result.Message = compose()
			result.Pagination.ReturnedCount = len(result.Items)
			result.Pagination.UpstreamTotal = result.Total
			result.Pagination.UpstreamTotalKnown = true
			result.Pagination.HasMore = result.Total > page*perPage
			result.Pagination.HasMoreKnown = true
			if result.IncompleteResults {
				result.Pagination.Truncated = true
			}
			// 截断原因可能同时来自上游标记与本轮页码收敛，两个都留，别互相覆盖。
			reasons := make([]string, 0, 2)
			if result.IncompleteResults {
				reasons = append(reasons, "GitHub marked this result set as incomplete")
			}
			if result.Message != "" {
				reasons = append(reasons, result.Message)
			}
			result.Pagination.StopReason = strings.Join(reasons, "; ")
			return result, nil
		}

		c.noteFailure(response.credential, kind, message, retryAfter)
		result.Outcome = outcome
		result.Message = compose(message)
		switch kind {
		case engine.FailureInvalidCredential:
			// 这把 token 被上游否定：换下一把（换账号）。
			continue
		case engine.FailureRateLimited:
			if token == nil || token.Account == "" {
				return result, nil
			}
			rateLimitedAccounts[token.Account] = true
			hasOtherAccount := false
			for j := index + 1; j < len(candidates); j++ {
				if candidates[j] != nil && !rateLimitedAccounts[candidates[j].Account] {
					hasOtherAccount = true
					break
				}
			}
			if !hasOtherAccount {
				return result, nil
			}
			continue
		default:
			return result, nil
		}
	}
	// 所有候选都试过仍没答上来：把最后一个结论交回去。
	return result, nil
}

// exhausted 说明"一把能用的凭据都没有"时的结论。它区分"根本没配"与"配了但都不能
// 用"，因为补救动作不同。
func (c *Client) exhausted(channel Channel) (Outcome, string, time.Time) {
	if len(c.tokens) == 0 {
		if channel.RequiresToken() {
			return OutcomeAuthRequired, "code search needs an authenticated token: GitHub answers 401 without one. Add a token under github in configs/config.yaml. This is not an empty result.", time.Time{}
		}
		return OutcomeSucceeded, "", time.Time{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	earliest := time.Time{}
	rejected := make([]string, 0, len(c.tokens))
	for _, token := range c.tokens {
		state := c.states[token.ID]
		if state == nil {
			continue
		}
		if state.rejected {
			rejected = append(rejected, token.ID)
			continue
		}
		if state.retryAfter.After(now) && (earliest.IsZero() || state.retryAfter.Before(earliest)) {
			earliest = state.retryAfter
		}
	}
	if len(rejected) == len(c.tokens) {
		return OutcomeAuthRequired, "every configured token was rejected by GitHub: " + strings.Join(rejected, ", ") + ". Fix the tokens under github in configs/config.yaml.", time.Time{}
	}
	if earliest.IsZero() {
		return OutcomeUpstreamError, "no github credential is currently usable", time.Time{}
	}
	return OutcomeRateLimited, fmt.Sprintf("every usable token is rate limited until %s. Quota is counted per account, so adding another token from the same account does not help; wait for the reset or add a token from another account. The query was not answered - this is not an empty result.", earliest.Format(time.RFC3339)), earliest
}

// decode 把搜索响应解析成结果条目。只取本地声明过的字段，其余不整段照抄。
func (r *Result) decode(channel Channel, body []byte) error {
	var payload struct {
		TotalCount        int               `json:"total_count"`
		IncompleteResults bool              `json:"incomplete_results"`
		Items             []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return errors.New("response is not the documented search payload")
	}
	r.Total = payload.TotalCount
	r.TotalKnown = true
	r.IncompleteResults = payload.IncompleteResults
	items := make([]Item, 0, len(payload.Items))
	for _, raw := range payload.Items {
		item, err := decodeItem(channel, raw)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	r.Items = items
	return nil
}

func decodeItem(channel Channel, raw json.RawMessage) (Item, error) {
	switch channel {
	case ChannelCode:
		var payload struct {
			Name       string  `json:"name"`
			Path       string  `json:"path"`
			SHA        string  `json:"sha"`
			URL        string  `json:"html_url"`
			Score      float64 `json:"score"`
			Repository struct {
				FullName string `json:"full_name"`
				Private  bool   `json:"private"`
			} `json:"repository"`
			TextMatches []struct {
				Property string `json:"property"`
				Fragment string `json:"fragment"`
			} `json:"text_matches"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return Item{}, errors.New("code result has an unexpected shape")
		}
		return Item{
			Kind:       channel.kind(),
			Title:      payload.Name,
			URL:        payload.URL,
			Repository: payload.Repository.FullName,
			Path:       payload.Path,
			SHA:        payload.SHA,
			Score:      payload.Score,
			Private:    payload.Repository.Private,
			Matches:    matchesOf(payload.TextMatches),
		}, nil
	case ChannelCommits:
		var payload struct {
			SHA    string  `json:"sha"`
			URL    string  `json:"html_url"`
			Score  float64 `json:"score"`
			Commit struct {
				Message string `json:"message"`
				Author  struct {
					Date string `json:"date"`
				} `json:"author"`
			} `json:"commit"`
			Repository struct {
				FullName string `json:"full_name"`
				Private  bool   `json:"private"`
			} `json:"repository"`
			TextMatches []struct {
				Property string `json:"property"`
				Fragment string `json:"fragment"`
			} `json:"text_matches"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return Item{}, errors.New("commit result has an unexpected shape")
		}
		return Item{
			Kind:       channel.kind(),
			Title:      firstLine(payload.Commit.Message),
			URL:        payload.URL,
			Repository: payload.Repository.FullName,
			SHA:        payload.SHA,
			UpdatedAt:  payload.Commit.Author.Date,
			Score:      payload.Score,
			Private:    payload.Repository.Private,
			Matches:    matchesOf(payload.TextMatches),
		}, nil
	case ChannelRepositories:
		var payload struct {
			FullName    string  `json:"full_name"`
			URL         string  `json:"html_url"`
			Description string  `json:"description"`
			Language    string  `json:"language"`
			Private     bool    `json:"private"`
			UpdatedAt   string  `json:"updated_at"`
			Stars       int     `json:"stargazers_count"`
			Score       float64 `json:"score"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return Item{}, errors.New("repository result has an unexpected shape")
		}
		return Item{
			Kind:      channel.kind(),
			Title:     payload.FullName,
			URL:       payload.URL,
			Language:  payload.Language,
			UpdatedAt: payload.UpdatedAt,
			Score:     payload.Score,
			Private:   payload.Private,
			Extra:     compactExtra(map[string]any{"description": payload.Description, "stargazers_count": payload.Stars}),
		}, nil
	case ChannelUsers:
		var payload struct {
			Login     string  `json:"login"`
			URL       string  `json:"html_url"`
			Type      string  `json:"type"`
			Score     float64 `json:"score"`
			SiteAdmin bool    `json:"site_admin"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return Item{}, errors.New("user result has an unexpected shape")
		}
		return Item{
			Kind:  channel.kind(),
			Title: payload.Login,
			URL:   payload.URL,
			Score: payload.Score,
			Extra: compactExtra(map[string]any{"type": payload.Type, "site_admin": payload.SiteAdmin}),
		}, nil
	case ChannelIssues:
		var payload struct {
			Number    int     `json:"number"`
			Title     string  `json:"title"`
			URL       string  `json:"html_url"`
			State     string  `json:"state"`
			Score     float64 `json:"score"`
			CreatedAt string  `json:"created_at"`
			UpdatedAt string  `json:"updated_at"`
			User      struct {
				Login string `json:"login"`
			} `json:"user"`
			RepositoryURL string `json:"repository_url"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return Item{}, errors.New("issue result has an unexpected shape")
		}
		return Item{
			Kind:      channel.kind(),
			Title:     payload.Title,
			URL:       payload.URL,
			State:     payload.State,
			UpdatedAt: payload.UpdatedAt,
			Score:     payload.Score,
			Extra: compactExtra(map[string]any{
				"number":         payload.Number,
				"repository_url": payload.RepositoryURL,
				"user":           payload.User.Login,
				"created_at":     payload.CreatedAt,
			}),
		}, nil
	default:
		return Item{}, fmt.Errorf("unsupported channel %q", channel)
	}
}

func matchesOf(matches []struct {
	Property string `json:"property"`
	Fragment string `json:"fragment"`
}) []Match {
	if len(matches) == 0 {
		return nil
	}
	result := make([]Match, 0, len(matches))
	for _, match := range matches {
		result = append(result, Match{Property: match.Property, Fragment: match.Fragment})
	}
	return result
}

// compactExtra 去掉空值与零值，避免 Extra 里出现一串没信息的字段。
func compactExtra(values map[string]any) map[string]any {
	kept := make(map[string]any, len(values))
	for key, value := range values {
		switch typed := value.(type) {
		case string:
			if strings.TrimSpace(typed) == "" {
				continue
			}
		case int:
			if typed == 0 {
				continue
			}
		case bool:
			if !typed {
				continue
			}
		case nil:
			continue
		}
		kept[key] = value
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func firstLine(message string) string {
	if index := strings.IndexByte(message, '\n'); index >= 0 {
		return truncate(strings.TrimSpace(message[:index]), 200)
	}
	return truncate(strings.TrimSpace(message), 200)
}

// hasSearchTerm 判断查询里有没有"检索词"。GitHub 只接受至少一个非限定词的查询；
// 本地先拦下来，省一次必然 422 的请求。
func hasSearchTerm(query string) bool {
	if strings.TrimSpace(query) == "" {
		return false
	}
	for _, field := range strings.Fields(query) {
		candidate := strings.TrimPrefix(field, "-")
		if candidate == "" {
			continue
		}
		colon := strings.IndexByte(candidate, ':')
		if colon <= 0 {
			// 不含冒号：是检索词。以冒号开头的非法字段也按检索词算，交给上游判。
			return true
		}
		// 冒号前有引号或空格说明这是 `"foo: bar"` 这类短语的一部分，算检索词。
		if strings.ContainsAny(candidate[:colon], "\"") {
			return true
		}
	}
	return false
}

func transportOutcome(err error) (Outcome, string) {
	switch {
	case errors.Is(err, context.Canceled):
		return OutcomeCanceled, "the call was canceled before GitHub answered"
	case errors.Is(err, context.DeadlineExceeded):
		return OutcomeTimeout, "the call timed out before GitHub answered"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return OutcomeTimeout, "the call timed out before GitHub answered"
	}
	// 网络层错误只带地址，不带查询结果：这里不回显 err 以外的任何内容。
	return OutcomeUpstreamError, "the call to GitHub failed before a verdict: " + err.Error()
}

func rateLimitFromHeaders(header http.Header, now time.Time) *RateLimitInfo {
	if header == nil {
		return nil
	}
	limit := header.Get("X-RateLimit-Limit")
	remaining := header.Get("X-RateLimit-Remaining")
	if limit == "" && remaining == "" {
		return nil
	}
	info := &RateLimitInfo{Resource: header.Get("X-RateLimit-Resource")}
	if parsed, err := strconv.Atoi(limit); err == nil {
		info.Limit = parsed
	}
	if parsed, err := strconv.Atoi(remaining); err == nil {
		info.Remaining = parsed
	}
	if reset := header.Get("X-RateLimit-Reset"); reset != "" {
		if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
			info.Reset = time.Unix(seconds, 0)
		}
	}
	return info
}

func channelNames() []string {
	names := make([]string, 0, len(Channels()))
	for _, channel := range Channels() {
		names = append(names, string(channel))
	}
	return names
}

func contains(values []string, value string) bool {
	for _, existing := range values {
		if existing == value {
			return true
		}
	}
	return false
}
