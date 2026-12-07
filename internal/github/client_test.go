package github_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeUpstream 记录收到的请求，并按调用序号返回脚本化的响应。
type fakeUpstream struct {
	mu       sync.Mutex
	requests []*http.Request
	handler  func(w http.ResponseWriter, r *http.Request, call int)
}

func newFakeUpstream(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, call int)) (*fakeUpstream, *httptest.Server) {
	t.Helper()
	upstream := &fakeUpstream{handler: handler}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.mu.Lock()
		upstream.requests = append(upstream.requests, r.Clone(context.Background()))
		call := len(upstream.requests)
		upstream.mu.Unlock()
		upstream.handler(w, r, call)
	}))
	t.Cleanup(server.Close)
	return upstream, server
}

func (f *fakeUpstream) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeUpstream) request(index int) *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[index]
}

func writeJSON(w http.ResponseWriter, status int, payload string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(payload))
}

func writeRateLimited(w http.ResponseWriter) {
	w.Header().Set("X-RateLimit-Limit", "10")
	w.Header().Set("X-RateLimit-Remaining", "0")
	w.Header().Set("X-RateLimit-Resource", "search")
	w.Header().Set("X-RateLimit-Reset", "1793000000")
	writeJSON(w, http.StatusForbidden, `{"message":"API rate limit exceeded for user ID 1."}`)
}

// 没有凭据时，代码搜索必须明确说"需要鉴权"，而不是回一个空结果。
func TestCodeSearchWithoutATokenAsksForAuthentication(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusUnauthorized, `{"message":"Requires authentication"}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, nil)

	result, err := client.SearchCode(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeAuthRequired, result.Outcome)
	assert.Contains(t, result.Message, "401")
	assert.Contains(t, result.Message, "not an empty result")
	assert.Empty(t, result.Items)
	assert.Zero(t, upstream.calls(), "a query that cannot be authenticated must not be sent at all")
}

// 提交搜索可以匿名：请求里不带 Authorization，结果照常解析。
func TestCommitSearchWorksAnonymously(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"total_count":1,"incomplete_results":false,"items":[
			{"sha":"abc123","html_url":"https://github.com/example/app/commit/abc123","score":1.0,
			 "commit":{"message":"fix: rotate the deploy token\n\nbody","author":{"date":"2026-09-19T02:00:00Z"}},
			 "repository":{"full_name":"example/app","private":false},
			 "text_matches":[{"property":"commit.message","fragment":"rotate the deploy token"}]}]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL, UserAgent: "unimap-test"}, nil)

	result, err := client.SearchCommits(context.Background(), "org:example rotate token", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeSucceeded, result.Outcome)
	assert.Equal(t, 1, result.Total)
	require.Len(t, result.Items, 1)
	assert.Equal(t, "commit", result.Items[0].Kind)
	assert.Equal(t, "fix: rotate the deploy token", result.Items[0].Title, "the title is the first line of the commit message")
	assert.Equal(t, "example/app", result.Items[0].Repository)
	require.Len(t, result.Items[0].Matches, 1)
	assert.Equal(t, "commit.message", result.Items[0].Matches[0].Property)
	assert.True(t, result.Pagination.UpstreamTotalKnown)
	assert.Empty(t, upstream.request(0).Header.Get("Authorization"), "anonymous search must not invent a token")
	assert.Equal(t, "unimap-test", upstream.request(0).Header.Get("User-Agent"))
}

func TestCodeSearchSendsTheTokenAndParsesHits(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"total_count":2,"incomplete_results":false,"items":[
			{"name":".env","path":"deploy/.env","sha":"deadbeef","html_url":"https://github.com/example/app/blob/main/deploy/.env","score":1.0,
			 "repository":{"full_name":"example/app","private":true},
			 "text_matches":[{"property":"content","fragment":"API_TOKEN=***"}]},
			{"name":"id_rsa","path":"keys/id_rsa","sha":"cafe","html_url":"https://github.com/example/app/blob/main/keys/id_rsa","score":0.5,
			 "repository":{"full_name":"example/app","private":false}}]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "github#one", Value: "fake-token-value", Account: "acct-a"}})

	result, err := client.SearchCode(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeSucceeded, result.Outcome)
	assert.Equal(t, "github#one", result.CredentialID)
	require.Len(t, result.Items, 2)
	assert.True(t, result.Items[0].Private)
	assert.Equal(t, "deploy/.env", result.Items[0].Path)

	request := upstream.request(0)
	assert.Equal(t, "/search/code", request.URL.Path)
	assert.Equal(t, "org:example filename:.env", request.URL.Query().Get("q"))
	assert.Equal(t, "Bearer fake-token-value", request.Header.Get("Authorization"))
	assert.Equal(t, "application/vnd.github.text-match+json", request.Header.Get("Accept"))
	assert.NotEmpty(t, request.Header.Get("X-GitHub-Api-Version"))
}

// 上游限制写在结果里一起返回，调用方不用去猜为什么漏了线索。
func TestEveryResultCarriesTheUpstreamLimits(t *testing.T) {
	_, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"total_count":0,"incomplete_results":false,"items":[]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, nil)

	result, err := client.SearchCommits(context.Background(), "org:example nothing-matches", github.SearchOptions{})
	require.NoError(t, err)
	// 上游明确回答了零条：这是 empty（确然没有），不是"不确定"。
	assert.Equal(t, github.OutcomeEmpty, result.Outcome)
	joined := strings.Join(result.Limits, "\n")
	for _, expected := range []string{"default branch", "384 KB", "at least one search term", "1000 results"} {
		assert.Contains(t, joined, expected)
	}
}

// 上游只在 commits 通道强制"必须含检索词"（2026-09-20 实测：commits 纯限定词 422，
// code/repositories/issues 同样查询 200）。本地校验按通道对齐，不误挡合法查询。
func TestSearchRejectsQueriesWithoutASearchTerm(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"total_count":0,"incomplete_results":false,"items":[]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "t", Value: "v"}})

	_, err := client.SearchCommits(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least one search term")
	assert.Zero(t, upstream.calls(), "a query the upstream would reject must not be sent")

	// 代码搜索的纯限定词查询上游是接受的，必须真的发出去。
	_, err = client.SearchCode(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, upstream.calls())

	// 空查询每个通道都被上游判 422，本地先拦，且不产生请求。
	for _, channel := range github.Channels() {
		_, err = client.Search(context.Background(), channel, "   ", github.SearchOptions{})
		require.Error(t, err, "channel %s must reject an empty query", channel)
	}
	assert.Equal(t, 1, upstream.calls(), "an empty query must never reach the upstream")
}

func TestSearchValidatesSortPerChannel(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"total_count":0,"incomplete_results":false,"items":[]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, nil)

	_, err := client.SearchCode(context.Background(), "org:example term", github.SearchOptions{Sort: "stars"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not accept sort")

	_, err = client.SearchCommits(context.Background(), "org:example term", github.SearchOptions{Sort: "author-date"})
	require.NoError(t, err)
	assert.Equal(t, "author-date", upstream.request(0).URL.Query().Get("sort"))

	_, err = client.SearchCommits(context.Background(), "org:example term", github.SearchOptions{Order: "sideways"})
	require.Error(t, err)
	_, err = client.Search(context.Background(), "nope", "org:example term", github.SearchOptions{})
	require.Error(t, err)
}

// 限流不是"没有结果"：结论必须是 rate_limited，并带上 reset 时间。
func TestRateLimitIsNotReportedAsAnEmptyResult(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeRateLimited(w)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "github#one", Value: "v", Account: "acct-a"}})

	result, err := client.SearchCode(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeRateLimited, result.Outcome)
	assert.Contains(t, result.Message, "rate limiting")
	assert.Contains(t, result.Message, "empty result")
	assert.Contains(t, result.Message, "per account")
	require.NotNil(t, result.RateLimit)
	assert.False(t, result.RateLimit.Reset.IsZero())
	assert.Equal(t, 1, upstream.calls(), "one account means one attempt: rotating tokens cannot add quota")
}

// 同账号的第二把 token 不增配额：限流时不换。
func TestRateLimitDoesNotRotateWithinOneAccount(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeRateLimited(w)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{
		{ID: "github#one", Value: "v1", Account: "same-account"},
		{ID: "github#two", Value: "v2", Account: "same-account"},
	})

	result, err := client.SearchCode(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeRateLimited, result.Outcome)
	assert.Equal(t, 1, upstream.calls())
	assert.Equal(t, []string{"github#one"}, result.Attempted)
}

// 换到另一个账号的凭据是有意义的，所以限流时允许换一次。
func TestRateLimitRotatesToAnotherAccount(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, call int) {
		if call == 1 {
			writeRateLimited(w)
			return
		}
		writeJSON(w, http.StatusOK, `{"total_count":0,"incomplete_results":false,"items":[]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{
		{ID: "github#one", Value: "v1", Account: "acct-a"},
		{ID: "github#two", Value: "v2", Account: "acct-b"},
	})

	result, err := client.SearchCode(context.Background(), "org:example filename:.env", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeEmpty, result.Outcome)
	assert.Equal(t, 2, upstream.calls())
	assert.Equal(t, []string{"github#one", "github#two"}, result.Attempted)
	assert.Equal(t, "github#two", result.CredentialID)
	assert.Equal(t, "Bearer v2", upstream.request(1).Header.Get("Authorization"))
}

// 401 说明这把 token 无效：换下一把，并且记住它别再试。
func TestRejectedTokenIsRotatedAndRemembered(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, call int) {
		if r.Header.Get("Authorization") == "Bearer bad" {
			writeJSON(w, http.StatusUnauthorized, `{"message":"Bad credentials"}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"total_count":1,"incomplete_results":false,"items":[
			{"name":"x","path":"x","sha":"1","html_url":"https://github.com/example/app/blob/main/x","score":1.0,"repository":{"full_name":"example/app","private":false}}]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{
		{ID: "github#bad", Value: "bad", Account: "acct-a"},
		{ID: "github#good", Value: "good", Account: "acct-b"},
	})

	result, err := client.SearchCode(context.Background(), "org:example term", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeSucceeded, result.Outcome)
	assert.Equal(t, []string{"github#bad", "github#good"}, result.Attempted)
	// 换了凭据才成功的结果不能被上一轮的 401 文案污染：那是 attempt 的历史
	// （attempted_credentials 与凭据状态已经记着），放进结论里会让人以为这次没搜到。
	assert.Empty(t, result.Message)
	assert.NotContains(t, result.Pagination.StopReason, "401")

	states := client.CredentialStates()
	require.Len(t, states, 2)
	assert.False(t, states[0].Usable)
	assert.Equal(t, engine.FailureInvalidCredential, states[0].Kind)
	assert.True(t, states[1].Usable)

	// 第二把被记住之后，下次只试好的那把。
	result, err = client.SearchCode(context.Background(), "org:example term", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"github#good"}, result.Attempted)
	assert.Equal(t, 3, upstream.calls())
}

// 私库命中的路径与片段只回给调用方，不进错误信息。
func TestPrivateHitsNeverLeakIntoErrorMessages(t *testing.T) {
	const secretPath = "internal/private-customer-data/keys.env"
	const secretFragment = "CUSTOMER_TOKEN=super-secret"
	_, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusForbidden, `{"message":"Forbidden","documentation_url":"https://docs.github.com",`+
			`"leaked_context":{"path":"`+secretPath+`","fragment":"`+secretFragment+`"}}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "github#one", Value: "v", Account: "acct-a"}})

	result, err := client.SearchCode(context.Background(), "org:example term", github.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeForbidden, result.Outcome)
	assert.NotContains(t, result.Message, secretPath)
	assert.NotContains(t, result.Message, secretFragment)
	assert.Contains(t, result.Message, "Forbidden", "the upstream's own short message is fine")

	// 网络层失败同样不带命中内容。
	broken := github.NewClient(github.Config{BaseURL: "http://127.0.0.1:1"}, []github.Token{{ID: "t", Value: "v"}})
	result, err = broken.SearchCode(context.Background(), "org:example term", github.SearchOptions{})
	require.NoError(t, err)
	assert.NotContains(t, result.Message, secretFragment)
}

func TestRateLimitEndpointParsesResources(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		assert.Equal(t, "/rate_limit", r.URL.Path)
		writeJSON(w, http.StatusOK, `{"resources":{
			"search":{"limit":30,"remaining":7,"reset":1793000000,"used":23},
			"code_search":{"limit":10,"remaining":0,"reset":1793000100,"used":10},
			"core":{"limit":60,"remaining":60,"reset":1793000200,"used":0}}}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "github#one", Value: "v"}})

	status, err := client.RateLimit(context.Background())
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeSucceeded, status.Outcome)
	require.Len(t, status.Resources, 3)
	assert.Equal(t, []string{"code_search", "core", "search"}, []string{
		status.Resources[0].Resource, status.Resources[1].Resource, status.Resources[2].Resource,
	}, "resources are sorted so the report is stable")
	assert.Equal(t, 0, status.Resources[0].Remaining)
	assert.Equal(t, 1793000100, int(status.Resources[0].Reset.Unix()))
	assert.Equal(t, 1, upstream.calls())
}

func TestRateLimitEndpointNeedsNoToken(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"resources":{"core":{"limit":60,"remaining":59,"reset":1793000200,"used":1}}}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, nil)

	status, err := client.RateLimit(context.Background())
	require.NoError(t, err)
	assert.Equal(t, github.OutcomeSucceeded, status.Outcome)
	assert.Empty(t, upstream.request(0).Header.Get("Authorization"), "the anonymous quota is still a real answer")
}

// 单次最多 1000 条：页码超出上限时收敛并说明，而不是把请求发出去撞上游的错误。
func TestPaginationIsClampedToTheUpstreamCeiling(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{"total_count":1,"incomplete_results":true,"items":[
			{"name":"x","path":"x","sha":"1","html_url":"https://github.com/example/app/blob/main/x","score":1.0,"repository":{"full_name":"example/app","private":false}}]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "t", Value: "v"}})

	result, err := client.SearchCode(context.Background(), "org:example term", github.SearchOptions{Page: 999, PerPage: 100})
	require.NoError(t, err)
	assert.Equal(t, "10", upstream.request(0).URL.Query().Get("page"), "10 pages of 100 is the upstream ceiling")
	assert.Equal(t, 10, result.Pagination.Page)
	assert.Contains(t, result.Message, "clamped")
	assert.True(t, result.Pagination.Truncated)
	assert.Contains(t, result.Pagination.StopReason, "incomplete")
}

func TestSearchRejectsBadInputBeforeCalling(t *testing.T) {
	upstream, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeJSON(w, http.StatusOK, `{}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "t", Value: "v"}})

	_, err := client.SearchCode(context.Background(), "org:example term", github.SearchOptions{PerPage: -5, Page: -1})
	require.NoError(t, err)
	assert.Equal(t, "30", upstream.request(0).URL.Query().Get("per_page"))
	assert.Equal(t, "1", upstream.request(0).URL.Query().Get("page"))

	var nilClient *github.Client
	_, err = nilClient.SearchCode(context.Background(), "term", github.SearchOptions{})
	require.Error(t, err)
}

func TestSearchDecodesEveryChannelShape(t *testing.T) {
	expectedKinds := map[github.Channel]string{
		github.ChannelRepositories: "repository",
		github.ChannelUsers:        "user",
		github.ChannelIssues:       "issue",
	}
	payloads := map[github.Channel]string{
		github.ChannelRepositories: `{"total_count":1,"incomplete_results":false,"items":[{"full_name":"example/app","html_url":"https://github.com/example/app","description":"demo","language":"Go","private":false,"updated_at":"2026-09-19T00:00:00Z","stargazers_count":12,"score":1.0}]}`,
		github.ChannelUsers:        `{"total_count":1,"incomplete_results":false,"items":[{"login":"example","html_url":"https://github.com/example","type":"Organization","score":1.0}]}`,
		github.ChannelIssues:       `{"total_count":1,"incomplete_results":false,"items":[{"number":7,"title":"leaked token","html_url":"https://github.com/example/app/issues/7","state":"open","score":1.0,"created_at":"2026-09-19T00:00:00Z","updated_at":"2026-09-19T01:00:00Z","user":{"login":"reporter"},"repository_url":"https://api.github.com/repos/example/app"}]}`,
	}
	for channel, payload := range payloads {
		t.Run(string(channel), func(t *testing.T) {
			_, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				writeJSON(w, http.StatusOK, payload)
			})
			client := github.NewClient(github.Config{BaseURL: server.URL}, nil)
			result, err := client.Search(context.Background(), channel, "org:example term", github.SearchOptions{})
			require.NoError(t, err)
			require.Equal(t, github.OutcomeSucceeded, result.Outcome)
			require.Len(t, result.Items, 1)
			assert.Equal(t, expectedKinds[channel], result.Items[0].Kind)
			assert.NotEmpty(t, result.Items[0].URL)
		})
	}
}

func TestRateLimitInfoIsExposedOnSuccess(t *testing.T) {
	_, server := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("X-RateLimit-Limit", "10")
		w.Header().Set("X-RateLimit-Remaining", "9")
		w.Header().Set("X-RateLimit-Resource", "code_search")
		writeJSON(w, http.StatusOK, `{"total_count":0,"incomplete_results":false,"items":[]}`)
	})
	client := github.NewClient(github.Config{BaseURL: server.URL}, []github.Token{{ID: "t", Value: "v"}})
	result, err := client.SearchCode(context.Background(), "org:example term", github.SearchOptions{})
	require.NoError(t, err)
	require.NotNil(t, result.RateLimit)
	assert.Equal(t, 9, result.RateLimit.Remaining)
	assert.Equal(t, "code_search", result.RateLimit.Resource)
}

// 额度信息在自检里要能直接消费：JSON 形态与 pool 的同名字段一致。
func TestCredentialStatesExposeLocalKnowledgeOnly(t *testing.T) {
	client := github.NewClient(github.Config{BaseURL: "http://127.0.0.1:1"}, []github.Token{
		{ID: "github#one", Value: "v1", Account: "acct-a"},
	})
	states := client.CredentialStates()
	require.Len(t, states, 1)
	assert.True(t, states[0].Usable)
	assert.Contains(t, states[0].Reason, "还没有用真实请求验证过")

	encoded, err := json.Marshal(states)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "v1", "credential states must never carry the token value")
	assert.Contains(t, string(encoded), "github#one")

	assert.Equal(t, []string{"github#one"}, client.TokenIDs())
	assert.True(t, client.HasCredentials())
	assert.False(t, github.NewClient(github.Config{}, nil).HasCredentials())
	_ = time.Now()
}
