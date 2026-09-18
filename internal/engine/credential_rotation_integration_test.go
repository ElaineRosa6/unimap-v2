package engine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
)

// fofaUpstream 按 Key 决定怎么回答，并数出每把 Key 被真正请求了几次。它存在的
// 意义是让轮换决策在一段真实 HTTP 上被验证：适配器解析上游报文、分类失败、池子
// 再决定换不换 Key，整条链路都参与，而不只是喂一个构造好的 CredentialError。
type fofaUpstream struct {
	mu    sync.Mutex
	calls map[string]int
}

func newFofaUpstream() *fofaUpstream {
	return &fofaUpstream{calls: make(map[string]int)}
}

func (u *fofaUpstream) callsFor(key string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls[key]
}

func (u *fofaUpstream) handle(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	u.mu.Lock()
	u.calls[key]++
	u.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch key {
	case "rejected":
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"API key 无效"}`))
	case "forbidden":
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"权限不足"}`))
	case "outage":
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"service unavailable"}`))
	case "throttled":
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":true,"errmsg":"请求过于频繁"}`))
	default:
		// 十列就是 FOFA 在 fields 里被要求的字段顺序。
		_, _ = w.Write([]byte(`{"error":false,"size":1,"results":[["203.0.113.7","443","https","https://203.0.113.7","login","nginx","HTTP/1.1 200","US","CA","SF"]]}`))
	}
}

func fofaMember(id, key, baseURL, quotaGroup string) pool.Member {
	return pool.Member{
		ID:         id,
		QuotaGroup: quotaGroup,
		Adapter:    engine.NewFofaAdapterWithBaseURL(key, "user@example.test", baseURL),
	}
}

func searchPool(t *testing.T, members []pool.Member) (*engine.SearchResult, error) {
	t.Helper()
	pooled, err := pool.New("fofa", members, pool.Options{})
	require.NoError(t, err)
	return pooled.Search(context.Background(), `title="login"`, engine.SearchOptions{PageSize: 1})
}

// 第一把 Key 被上游拒绝时，池子换到第二把，并把结果的归属记在第二把上。
func TestPoolRotatesOnRejectedKeyOverRealHTTP(t *testing.T) {
	upstream := newFofaUpstream()
	server := httptest.NewServer(http.HandlerFunc(upstream.handle))
	defer server.Close()

	result, err := searchPool(t, []pool.Member{
		fofaMember("fofa#0", "rejected", server.URL, ""),
		fofaMember("fofa#1", "good", server.URL, ""),
	})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	assert.Equal(t, "203.0.113.7", result.Assets[0].IP)
	assert.Equal(t, "fofa#1", result.CredentialID, "结果要归到真正出结果的那把 Key")
	assert.Equal(t, 1, upstream.callsFor("rejected"))
	assert.Equal(t, 1, upstream.callsFor("good"))
}

// 权限不足和上游故障都不是这把 Key 的问题：换 Key 不会让问题消失，池子不许去动
// 另一把凭据。这是"先分类再换 Key"的核心否命题，必须在真实 HTTP 上成立。
func TestPoolDoesNotRotateOnPermissionOrOutageOverRealHTTP(t *testing.T) {
	for _, tc := range []struct{ name, key string }{
		{name: "403 权限不足", key: "forbidden"},
		{name: "503 上游故障", key: "outage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newFofaUpstream()
			server := httptest.NewServer(http.HandlerFunc(upstream.handle))
			defer server.Close()

			_, err := searchPool(t, []pool.Member{
				fofaMember("fofa#0", tc.key, server.URL, ""),
				fofaMember("fofa#1", "good", server.URL, ""),
			})
			require.Error(t, err)
			assert.Equal(t, 1, upstream.callsFor(tc.key), "这一把 Key 只该被请求一次")
			assert.Equal(t, 0, upstream.callsFor("good"), "不该拿另一把 Key 去重复一个与凭据无关的失败")
		})
	}
}

// 限流是这把 Key 的问题，换一把有救——前提是两把 Key 不共用同一份额度。
func TestPoolRotatesOnThrottledOverRealHTTP(t *testing.T) {
	upstream := newFofaUpstream()
	server := httptest.NewServer(http.HandlerFunc(upstream.handle))
	defer server.Close()

	result, err := searchPool(t, []pool.Member{
		fofaMember("fofa#0", "throttled", server.URL, ""),
		fofaMember("fofa#1", "good", server.URL, ""),
	})
	require.NoError(t, err)
	assert.Equal(t, "fofa#1", result.CredentialID)
	assert.Equal(t, 1, upstream.callsFor("throttled"))
}

// 但同 quota_group 的成员共用一份额度：一个被限流说明整组都在限流，换同组另一把
// Key 只是把同一笔账再撞一次。池子因此不该发出第二个请求。
func TestPoolDoesNotRotateWithinOneQuotaGroupOverRealHTTP(t *testing.T) {
	upstream := newFofaUpstream()
	server := httptest.NewServer(http.HandlerFunc(upstream.handle))
	defer server.Close()

	_, err := searchPool(t, []pool.Member{
		fofaMember("fofa#0", "throttled", server.URL, "org-a"),
		fofaMember("fofa#1", "good", server.URL, "org-a"),
	})
	require.Error(t, err)
	assert.Equal(t, 1, upstream.callsFor("throttled"))
	assert.Equal(t, 0, upstream.callsFor("good"), "同一份额度下的另一把 Key 不该被尝试")
}
