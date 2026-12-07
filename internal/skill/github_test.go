package skill_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/github"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGitHub 记录收到的查询，并返回脚本化结果。
type fakeGitHub struct {
	result    github.Result
	err       error
	hasToken  bool
	channel   github.Channel
	query     string
	options   github.SearchOptions
	callCount int
}

func (f *fakeGitHub) Search(_ context.Context, channel github.Channel, query string, opts github.SearchOptions) (github.Result, error) {
	f.callCount++
	f.channel = channel
	f.query = query
	f.options = opts
	return f.result, f.err
}

func (f *fakeGitHub) HasCredentials() bool { return f.hasToken }

// 描述里必须写明上游写死的限制：默认分支、384 KB、检索词规则、1000 条上限、
// 配额按账号、私库命中只回给调用方。少一句，调用方就可能把"翻不到"当"不存在"。
func TestSearchGitHubSkillDescriptionStatesTheUpstreamLimits(t *testing.T) {
	target := skill.NewSearchGitHubSkill(&fakeGitHub{})
	assert.Equal(t, "search_github", target.Name())
	assert.True(t, target.IsEnabled())

	description := target.Description()
	for _, expected := range []string{"default branch", "384 KB", "at least one real search term", "1000 results", "counted per GitHub account", "never written to logs"} {
		assert.Contains(t, description, expected)
	}
	assert.Equal(t, description, target.GetSchema().Description, "工具描述与 schema 描述只能有一份")
}

// 没有客户端时不注册：IsEnabled 为 false，执行时给出明确错误而不是假装成功。
func TestSearchGitHubSkillWithoutAClientIsDisabled(t *testing.T) {
	target := skill.NewSearchGitHubSkill(nil)
	assert.False(t, target.IsEnabled())

	_, err := target.Execute(context.Background(), map[string]interface{}{"channel": "code", "query": "term"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "github client is not configured")
}

// 参数原样传给客户端：技能不自己再抄一遍通道与 sort 规则（那会变成两份规则）。
func TestSearchGitHubSkillPassesChannelQueryAndPagingThrough(t *testing.T) {
	fake := &fakeGitHub{result: github.Result{Channel: "code", Outcome: github.OutcomeSucceeded, Items: []github.Item{}}}
	_, err := skill.NewSearchGitHubSkill(fake).Execute(context.Background(), map[string]interface{}{
		"channel":  "code",
		"query":    "org:example filename:.env",
		"page":     float64(2),
		"per_page": float64(50),
		"sort":     "",
		"order":    "desc",
	})
	require.NoError(t, err)
	assert.Equal(t, github.ChannelCode, fake.channel)
	assert.Equal(t, "org:example filename:.env", fake.query)
	assert.Equal(t, github.SearchOptions{Page: 2, PerPage: 50, Order: "desc"}, fake.options)
}

// 缺 query 是本地的参数错误（MISSING_PARAMETER），不是"上游没答上来"。
func TestSearchGitHubSkillRequiresAQuery(t *testing.T) {
	fake := &fakeGitHub{}
	_, err := skill.NewSearchGitHubSkill(fake).Execute(context.Background(), map[string]interface{}{"channel": "code"})
	require.Error(t, err)
	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "MISSING_PARAMETER", skillErr.Code)
	assert.Zero(t, fake.callCount, "本地参数错误不该发出任何请求")
}

// 客户端的参数校验错误要原样交回，并归到 INVALID_PARAMETER：例如未知通道、
// commits 通道的纯限定词查询、非法 sort 取值。
func TestSearchGitHubSkillSurfacesClientValidationErrors(t *testing.T) {
	fake := &fakeGitHub{err: errors.New("unknown github channel \"nope\": use code, commits, repositories, users, issues")}
	_, err := skill.NewSearchGitHubSkill(fake).Execute(context.Background(), map[string]interface{}{"channel": "nope", "query": "term"})
	require.Error(t, err)
	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "INVALID_PARAMETER", skillErr.Code)
	assert.Contains(t, skillErr.Message, "unknown github channel")
}

// 限流这类"上游没答上来"不经过 error：结果照常返回，由 outcome 说明。
func TestSearchGitHubSkillReturnsNonAnswersAsOutcomes(t *testing.T) {
	fake := &fakeGitHub{result: github.Result{
		Channel: "code",
		Outcome: github.OutcomeRateLimited,
		Message: "GitHub is rate limiting this account (HTTP 403).",
		Items:   []github.Item{},
		Limits:  append([]string(nil), github.ChannelLimits...),
	}}
	result, err := skill.NewSearchGitHubSkill(fake).Execute(context.Background(), map[string]interface{}{"channel": "code", "query": "org:example term"})
	require.NoError(t, err)

	search, ok := result.(github.Result)
	require.True(t, ok, "the tool must return the client result unchanged")
	assert.Equal(t, github.OutcomeRateLimited, search.Outcome)
	assert.Empty(t, search.Items)
	assert.NotEmpty(t, search.Limits, "每次结果都要带上上游限制")
}

func TestGitHubRateLimitSkillReadsTheCounters(t *testing.T) {
	target := skill.NewGitHubRateLimitSkill(fakeRateLimit{status: github.RateLimitStatus{
		Outcome:   github.OutcomeSucceeded,
		Resources: []github.RateLimitResource{{Resource: "code_search", Limit: 10, Remaining: 9}},
	}})
	assert.Equal(t, "github_rate_limit", target.Name())
	assert.True(t, target.IsEnabled())
	assert.Contains(t, target.Description(), "does not consume search quota")

	result, err := target.Execute(context.Background(), nil)
	require.NoError(t, err)
	status, ok := result.(github.RateLimitStatus)
	require.True(t, ok)
	require.Len(t, status.Resources, 1)
	assert.Equal(t, 9, status.Resources[0].Remaining)
}

type fakeRateLimit struct {
	status github.RateLimitStatus
	err    error
}

func (f fakeRateLimit) RateLimit(context.Context) (github.RateLimitStatus, error) {
	return f.status, f.err
}
