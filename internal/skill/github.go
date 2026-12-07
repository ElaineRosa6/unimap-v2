package skill

import (
	"context"

	"github.com/ElaineRosa6/unimap-v2/internal/github"
)

// GitHubSearcher 是技能需要的 GitHub 搜索视图，便于用假客户端测试技能本身。
// HasCredentials 让工具能如实说明"现在有没有凭据"：代码搜索没有凭据必然返回
// auth_required，调用方该先知道这件事，而不是撞一次 401。
type GitHubSearcher interface {
	Search(ctx context.Context, channel github.Channel, query string, opts github.SearchOptions) (github.Result, error)
	HasCredentials() bool
}

// GitHubRateLimiter 是额度查询视图。它读 GET /rate_limit：那个端点不消耗搜索
// 配额，所以可以安全地用它回答"现在还能不能搜、要等到什么时候"。
type GitHubRateLimiter interface {
	RateLimit(ctx context.Context) (github.RateLimitStatus, error)
}

// gitHubSearchDescription 把上游写死的限制一次写全。它们不是本服务的实现细节，
// 而是"这条线索为什么可能缺"的解释：默认分支、384 KB、单次 1000 条、配额按账号、
// 私库命中只回给调用方。少写任何一句，调用方都可能把"翻不到"当成"不存在"。
const gitHubSearchDescription = "Search GitHub through its REST search API. Five channels: code (authentication is required - without a credential the upstream answers 401 and this tool returns auth_required, never an empty result), commits, repositories, users and issues (these four work anonymously; an anonymous call only sees public resources). Hard upstream limits this service cannot lift: code search only looks at the default branch of each repository, so code that exists only in another branch or tag is invisible - reach historical code through commit search, which matches the commit message instead; code search only indexes files smaller than 384 KB; commit search needs at least one real search term, while code, repositories, users and issues also accept qualifier-only queries such as org:example filename:.env; and one query exposes at most 1000 results no matter how you page. Quota is counted per GitHub account, so a second token from the same account adds no quota: when the answer is rate_limited, rate_limit carries the reset time and the run must be reported as unresolved rather than as a confirmed absence. Hits from private repositories you are allowed to read are returned to you and are never written to logs or error messages. Every non-answer (auth_required, rate_limited, forbidden, timeout, upstream_error, canceled) comes back as that outcome with an empty item list: only outcome=empty means the upstream confirmed zero matches."

// SearchGitHubSkill 走 GitHub 搜索 API 的五条通道。服务端直连 api.github.com，
// 不抓 github.com/search 网页、不塞任何浏览器 session 或 Cookie。
type SearchGitHubSkill struct {
	searcher GitHubSearcher
}

func NewSearchGitHubSkill(searcher GitHubSearcher) *SearchGitHubSkill {
	return &SearchGitHubSkill{searcher: searcher}
}

func (s *SearchGitHubSkill) Name() string {
	return "search_github"
}

func (s *SearchGitHubSkill) Description() string {
	return gitHubSearchDescription
}

func (s *SearchGitHubSkill) Version() string {
	return "1.0.0"
}

func (s *SearchGitHubSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.searcher == nil {
		return nil, ErrGitHubSearchFailed(errGitHubNotConfigured)
	}
	channel := github.Channel(paramString(params, "channel"))
	query := paramString(params, "query")
	if query == "" {
		return nil, ErrMissingParameter("query")
	}
	// 通道名、查询形态、sort 取值这三件事的校验都在客户端里一处完成：技能再抄
	// 一遍就会有两份规则，早晚各漂各的。
	result, err := s.searcher.Search(ctx, channel, query, github.SearchOptions{
		Page:    paramInt(params, "page", 1),
		PerPage: paramInt(params, "per_page", 30),
		Sort:    paramString(params, "sort"),
		Order:   paramString(params, "order"),
	})
	if err != nil {
		return nil, &SkillError{Code: "INVALID_PARAMETER", Message: err.Error()}
	}
	return result, nil
}

func (s *SearchGitHubSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "search_github",
		Description: gitHubSearchDescription,
		Parameters: []ParameterSchema{
			{
				Name:        "channel",
				Type:        "string",
				Description: "Which search to run: code (needs a credential), commits, repositories, users or issues. The channel decides the item shape and which sort values are legal",
				Required:    true,
			},
			{
				Name:        "query",
				Type:        "string",
				Description: "GitHub search syntax, e.g. org:example filename:.env, or repo:example/app \"api_key\" in:file. Qualifiers alone are only rejected on commits; an empty query is rejected everywhere",
				Required:    true,
				MinLength:   1,
			},
			{
				Name:        "page",
				Type:        "integer",
				Description: "1-based result page. Pages past the 1000-result ceiling are clamped down with a note in message rather than sent",
				Required:    false,
				Default:     1,
			},
			{
				Name:        "per_page",
				Type:        "integer",
				Description: "Results per page, 1-100 (the upstream maximum). Defaults to 30",
				Required:    false,
				Default:     30,
			},
			{
				Name:        "sort",
				Type:        "string",
				Description: "Channel-specific sort order: commits accepts author-date or committer-date; repositories accepts stars, forks, help-wanted-issues or updated; users accepts followers, repositories or joined; issues accepts comments, created, updated, reactions, interactions or a reactions-* bucket; code accepts none (relevance only). Omit for relevance",
				Required:    false,
			},
			{
				Name:        "order",
				Type:        "string",
				Description: "asc or desc; only meaningful together with sort",
				Required:    false,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "One search's answer. Read outcome first: succeeded and empty are upstream answers, everything else means the upstream did not answer and the item list is empty because of that - never read a non-answer as 'no matches'. Pagination, rate_limit and limits are evidence attached to this same call",
			Required:    []string{"channel", "query", "outcome", "items", "pagination", "limits"},
			Properties: map[string]interface{}{
				"channel":               scalarProp("string", "Which channel answered"),
				"query":                 scalarProp("string", "The query as it was sent"),
				"outcome":               enumProp("string", "How this call ended", "succeeded", "empty", "auth_required", "rate_limited", "forbidden", "upstream_error", "timeout", "canceled"),
				"message":               scalarProp("string", "Why this outcome, and what to do next; absent on a plain success"),
				"total":                 scalarProp("integer", "Upstream match count; only meaningful when total_known is true and outcome is succeeded or empty"),
				"total_known":           scalarProp("boolean", "False means the upstream reported no count: the zero value is unknown, not zero matches"),
				"incomplete_results":    scalarProp("boolean", "Upstream's own flag that it answered with a partial match set"),
				"items":                 arrayProp("The hits, in upstream relevance order", objectProp("One hit; the fields present depend on the channel", []string{"kind", "url"}, map[string]interface{}{"kind": enumProp("string", "What this hit is", "code", "commit", "repository", "user", "issue"), "title": scalarProp("string", "File name, commit subject, repository full name, login or issue title"), "url": scalarProp("string", "Human-readable link to the hit"), "repository": scalarProp("string", "Repository full name when the hit belongs to one"), "path": scalarProp("string", "File path inside the repository (code hits)"), "sha": scalarProp("string", "Blob or commit SHA (code and commit hits)"), "language": scalarProp("string", "Detected language (code and repository hits)"), "state": scalarProp("string", "Issue state, or the account type for user hits"), "updated_at": scalarProp("string", "Upstream timestamp (RFC3339)"), "score": scalarProp("number", "Upstream relevance score"), "private": scalarProp("boolean", "True when this hit comes from a private repository you can read; such hits are returned to you and never written to logs"), "matches": arrayProp("Text-match fragments the upstream pointed at, present when the channel supports text-match", objectProp("One fragment", []string{"property"}, map[string]interface{}{"property": scalarProp("string", "Which field the fragment came from"), "fragment": scalarProp("string", "The matched snippet")})), "extra": mapProp("Upstream fields this service declares but keeps out of the generic fields", scalarProp("string", ""))})),
				"pagination":            paginationSchema(),
				"credential_id":         scalarProp("string", "Which credential slot answered; a slot id, never a token"),
				"attempted_credentials": stringListProp("Slot ids tried before this answer, in order (runtime state, not secrets)"),
				"rate_limit":            objectProp("Quota of the answering credential, as the response headers reported it", nil, map[string]interface{}{"resource": scalarProp("string", "Which upstream bucket (e.g. code_search, search, core)"), "limit": scalarProp("integer", "Bucket size"), "remaining": scalarProp("integer", "Requests left in this window"), "reset": scalarProp("string", "When the window resets (RFC3339)")}),
				"limits":                stringListProp("The upstream limits that explain why this result set may be incomplete (default branch only, 384 KB, one search term on commits, 1000 results, anonymous sees public resources)"),
			},
		},
	}
}

func (s *SearchGitHubSkill) IsEnabled() bool {
	return s.searcher != nil
}

// gitHubRateLimitDescription 说明这个工具的用途：在决定"现在搜还是等一会"之前
// 先看额度，而不是靠试错去撞限流。
const gitHubRateLimitDescription = "Read the GitHub rate-limit counters (GET /rate_limit) for the current credentials, per upstream bucket. This endpoint does not consume search quota, so it is safe to call before deciding whether to search now or wait. Quota is counted per GitHub account: several tokens from one account share one bucket, so look at remaining and reset rather than at how many credentials are configured. The buckets that matter here are code_search (code search, 10 requests per minute), search (commits, repositories, users and issues, 30 requests per minute) and core (this call itself)."

// GitHubRateLimitSkill 读 GitHub 的额度端点。
type GitHubRateLimitSkill struct {
	limiter GitHubRateLimiter
}

func NewGitHubRateLimitSkill(limiter GitHubRateLimiter) *GitHubRateLimitSkill {
	return &GitHubRateLimitSkill{limiter: limiter}
}

func (s *GitHubRateLimitSkill) Name() string {
	return "github_rate_limit"
}

func (s *GitHubRateLimitSkill) Description() string {
	return gitHubRateLimitDescription
}

func (s *GitHubRateLimitSkill) Version() string {
	return "1.0.0"
}

func (s *GitHubRateLimitSkill) Execute(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.limiter == nil {
		return nil, ErrGitHubSearchFailed(errGitHubNotConfigured)
	}
	status, err := s.limiter.RateLimit(ctx)
	if err != nil {
		return nil, ErrGitHubSearchFailed(err)
	}
	return status, nil
}

func (s *GitHubRateLimitSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "github_rate_limit",
		Description: gitHubRateLimitDescription,
		Parameters:  []ParameterSchema{},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "The per-bucket counters GitHub reports for the credential that answered. An outcome other than succeeded means the counters could not be read - that is not the same as an exhausted quota",
			Required:    []string{"outcome", "resources"},
			Properties: map[string]interface{}{
				"outcome":               enumProp("string", "Whether the counters could be read", "succeeded", "auth_required", "rate_limited", "forbidden", "upstream_error", "timeout", "canceled"),
				"message":               scalarProp("string", "Why the counters are missing, when they are"),
				"credential_id":         scalarProp("string", "Which credential slot answered; a slot id, never a token"),
				"attempted_credentials": stringListProp("Slot ids tried before this answer, in order"),
				"resources":             arrayProp("One entry per upstream bucket, sorted by name", objectProp("One bucket's counters", []string{"resource", "limit", "remaining", "used"}, map[string]interface{}{"resource": scalarProp("string", "Bucket name"), "limit": scalarProp("integer", "Bucket size"), "remaining": scalarProp("integer", "Requests left"), "used": scalarProp("integer", "Requests used in this window"), "reset": scalarProp("string", "When the window resets (RFC3339)")})),
			},
		},
	}
}

func (s *GitHubRateLimitSkill) IsEnabled() bool {
	return s.limiter != nil
}
