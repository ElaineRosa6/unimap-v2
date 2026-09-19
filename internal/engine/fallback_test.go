package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubChannel 是一条可编程的认证通道，用来把"换通道"的条件写清楚。
type stubChannel struct {
	name       string
	authed     bool
	authMethod AuthMethod
	calls      int
	result     *SearchResult
	err        error
	quotaErr   error
}

func (s *stubChannel) Meta() EngineMeta {
	return EngineMeta{Name: s.name, AuthMethod: s.authMethod, Enabled: true}
}

func (s *stubChannel) Capabilities() EngineCapabilities { return EngineCapabilities{Name: s.name} }

func (s *stubChannel) Authenticate(context.Context) error { return nil }

func (s *stubChannel) Search(context.Context, string, SearchOptions) (*SearchResult, error) {
	s.calls++
	return s.result, s.err
}

func (s *stubChannel) GetQuota(context.Context) (*QuotaStatus, error) {
	if s.quotaErr != nil {
		return nil, s.quotaErr
	}
	return &QuotaStatus{Engine: s.name}, nil
}

func (s *stubChannel) IsAuthenticated() bool { return s.authed }

func (s *stubChannel) SetProxy(string) {}

func resultWithChannel(channel string) *SearchResult {
	return &SearchResult{Stats: &SearchStats{Channel: channel}}
}

// 只有"这次失败证明了凭据或权益不成立"才值得换通道。上游故障、网络错误和取消
// 描述的是这次运行或上游服务，换一条通道只会把同一笔失败再花一次。
func TestFallbackAdapterChangesChannelOnlyOnCredentialFailures(t *testing.T) {
	cases := []struct {
		name         string
		err          error
		wantFallback bool
	}{
		{"key rejected", SearchFailureWithKind("stub", FailureInvalidCredential, 401, "key rejected", nil), true},
		{"rate limited", SearchFailureWithKind("stub", FailureRateLimited, 429, "slow down", nil), true},
		{"quota exhausted", SearchFailureWithKind("stub", FailureQuotaExhausted, 402, "no balance", nil), true},
		{"plan restriction", SearchFailureWithKind("stub", FailureForbidden, 403, "plan excludes api", nil), true},
		{"no usable credential", fmt.Errorf("engine stub: %w", ErrNoUsableCredential), true},
		{"upstream failure", SearchFailureWithKind("stub", FailureUpstream, 503, "maintenance", nil), false},
		{"network failure", SearchFailureWithKind("stub", FailureNetwork, 0, "dial tcp", nil), false},
		{"unclassified", errors.New("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			primary := &stubChannel{name: "stub", authed: true, authMethod: AuthMethodAPIKey, err: tc.err}
			fallback := &stubChannel{name: "stub", authed: true, authMethod: AuthMethodCookie, result: resultWithChannel("cookie")}
			adapter := NewFallbackAdapter("stub", primary, fallback)

			result, err := adapter.Search(context.Background(), "q", SearchOptions{})

			if !tc.wantFallback {
				require.Error(t, err)
				assert.Equal(t, 0, fallback.calls, "不该换通道")
				assert.Nil(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, fallback.calls, "应该换到浏览器会话通道")
			require.NotNil(t, result)
			assert.Equal(t, SourceBrowser, result.Source)
			assert.True(t, result.Degraded, "回退成功的条目要标明不是一路顺风拿到的")
			assert.Contains(t, result.DegradedReason, "stub")
		})
	}
}

// 取消和超时不是对凭据的判断，池子的冷却也不是对凭据的判断；但取消时连回退都
// 不该发起——整次运行已经结束了。
func TestFallbackAdapterSkipsFallbackWhenRunIsOver(t *testing.T) {
	primary := &stubChannel{name: "stub", authed: true, err: SearchFailureWithKind("stub", FailureInvalidCredential, 401, "key rejected", nil)}
	fallback := &stubChannel{name: "stub", authed: true, result: resultWithChannel("cookie")}
	adapter := NewFallbackAdapter("stub", primary, fallback)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := adapter.Search(ctx, "q", SearchOptions{})
	require.Error(t, err)
	assert.Equal(t, 0, fallback.calls, "运行已取消时不该再发起回退请求")
}

// 回退没配凭据时不应该包壳：包了会让"这台引擎有回退"看起来像真的。
func TestNewFallbackAdapterKeepsPrimaryWhenSessionIsNotConfigured(t *testing.T) {
	primary := &stubChannel{name: "stub", authed: true, authMethod: AuthMethodAPIKey}
	unconfigured := &stubChannel{name: "stub", authed: false, authMethod: AuthMethodCookie}

	assert.Same(t, primary, NewFallbackAdapter("stub", primary, unconfigured))
	assert.Same(t, primary, NewFallbackAdapter("stub", primary, nil))

	configured := &stubChannel{name: "stub", authed: true, authMethod: AuthMethodCookie}
	assert.IsType(t, &FallbackAdapter{}, NewFallbackAdapter("stub", primary, configured))
}

// 两条通道都失败时，主通道的原因不能被回退的失败覆盖。
func TestFallbackAdapterReportsBothChannelFailures(t *testing.T) {
	primaryErr := SearchFailureWithKind("stub", FailureInvalidCredential, 401, "key rejected", nil)
	fallbackErr := SearchFailureWithKind("stub", FailureInvalidCredential, 401, "session expired", nil)
	primary := &stubChannel{name: "stub", authed: true, err: primaryErr}
	fallback := &stubChannel{name: "stub", authed: true, err: fallbackErr}

	_, err := NewFallbackAdapter("stub", primary, fallback).Search(context.Background(), "q", SearchOptions{})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "api channel failed")
	assert.Contains(t, err.Error(), "browser channel fallback also failed")
	assert.True(t, errors.Is(err, fallbackErr), "回退失败要能被 errors.Is 识别")
}

// 主通道正常时，结果要报 api，且不该碰回退通道。
func TestFallbackAdapterReportsPrimarySourceWhenAPISucceeds(t *testing.T) {
	primary := &stubChannel{name: "stub", authed: true, authMethod: AuthMethodAPIKey, result: resultWithChannel("api")}
	fallback := &stubChannel{name: "stub", authed: true, result: resultWithChannel("cookie")}

	result, err := NewFallbackAdapter("stub", primary, fallback).Search(context.Background(), "q", SearchOptions{})

	require.NoError(t, err)
	assert.Equal(t, SourceAPI, result.ResolveSource())
	assert.False(t, result.Degraded)
	assert.Equal(t, 0, fallback.calls)
}

// 会话通道被上游明确拒绝后，健康检查要能报"登录态已失效"，而不是只说"已配置"。
func TestCookieChannelReportsSessionExpiryAfterUpstreamRejectsCookies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"message":"登录已失效，请重新登录"}`))
	}))
	defer server.Close()

	session := NewQuakeAdapterWithCookie([]CookieConfig{{Name: "session", Value: "stale", Domain: "127.0.0.1", Path: "/"}})
	session.baseURL = server.URL

	reporter, ok := any(session).(ChannelReporter)
	require.True(t, ok, "浏览器登录态适配器要能报通道状态")
	before := reporter.Channels()
	require.Len(t, before, 1)
	assert.False(t, before[0].SessionExpired, "还没被拒绝过时不该报失效")

	_, err := session.Search(context.Background(), `ip:"127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1})
	require.Error(t, err)

	after := reporter.Channels()
	require.Len(t, after, 1)
	assert.True(t, after[0].SessionExpired, "上游拒绝过之后要报登录态已失效")
	assert.Equal(t, SourceBrowser, after[0].Source)
	assert.Contains(t, after[0].LastError, "401")
}

// 组合适配器要把两条通道各自的状态都报出来，并且回退次数可复核。
func TestFallbackAdapterChannelsReportBothSides(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"message":"登录已失效"}`))
	}))
	defer server.Close()

	session := NewQuakeAdapterWithCookie([]CookieConfig{{Name: "session", Value: "stale", Domain: "127.0.0.1", Path: "/"}})
	session.baseURL = server.URL
	primary := &stubChannel{name: "quake", authed: true, authMethod: AuthMethodAPIKey,
		err: SearchFailureWithKind("quake", FailureQuotaExhausted, 402, "no balance", nil)}

	adapter := NewFallbackAdapter("quake", primary, session)
	if _, err := adapter.Search(context.Background(), "q", SearchOptions{}); err == nil {
		t.Fatal("两条通道都失败时不该报成功")
	}

	reporter, ok := adapter.(ChannelReporter)
	require.True(t, ok)
	channels := reporter.Channels()
	require.Len(t, channels, 2)
	assert.Equal(t, SourceAPI, channels[0].Source)
	assert.Equal(t, SourceBrowser, channels[1].Source)
}

func TestSearchResultResolveSourceMapsChannelNames(t *testing.T) {
	assert.Equal(t, SourceAPI, resultWithChannel("api").ResolveSource())
	assert.Equal(t, SourceBrowser, resultWithChannel("cookie").ResolveSource())
	assert.Equal(t, SourceBrowser, (&SearchResult{Source: SourceBrowser, Stats: &SearchStats{Channel: "api"}}).ResolveSource())
	assert.Empty(t, (&SearchResult{}).ResolveSource())
	assert.Empty(t, (*SearchResult)(nil).ResolveSource())
}

func TestSessionStateIgnoresFailuresThatDoNotProveExpiry(t *testing.T) {
	state := &sessionState{}
	state.markFailure(SearchFailureWithKind("quake", FailureUpstream, 503, "maintenance", nil), time.Now())
	assert.False(t, state.expiredNow(), "上游故障不能变成\"需要重新登录\"的假警报")
	assert.Empty(t, state.lastErrorText())

	state.markFailure(SearchFailureWithKind("quake", FailureInvalidCredential, 401, "登录已失效", nil), time.Now())
	assert.True(t, state.expiredNow())
	assert.True(t, strings.Contains(state.lastErrorText(), "401"))

	state.markSuccess(time.Now())
	assert.False(t, state.expiredNow(), "上游重新接受这份登录态后要清掉标记")
}
