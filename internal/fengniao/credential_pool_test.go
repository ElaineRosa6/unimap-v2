package fengniao

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/credpool"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 风鸟的槽位选择和冷却记忆走的是与空间搜索引擎同一个 credpool 游标：被上游拒绝
// 的那把 Key 进入冷却，同一个客户端的下一次调用直接跳过它，不再把同一个失败撞
// 第二遍。
func TestRejectedKeyIsRememberedAcrossCalls(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Query().Get("apikey") == "secret-1" {
			writeJSON(t, w, `{"code":9999,"msg":"apikey不合法","data":null,"success":false}`)
			return
		}
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[],"totalCount":0},"success":true}`)
	}))
	defer server.Close()

	client := NewClient(Config{
		Enabled: true, BaseURL: server.URL, Timeout: DefaultTimeout,
		Keys: []Key{key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2")},
	})
	dimension, _ := ParseDimension("B1")

	if _, err := client.Fetch(context.Background(), "entid", dimension); err != nil {
		t.Fatalf("第一把被拒绝后应换到第二把: %v", err)
	}
	if requests != 2 {
		t.Fatalf("第一次调用应各试一把，实际请求 %d 次", requests)
	}

	if _, err := client.Fetch(context.Background(), "entid", dimension); err != nil {
		t.Fatalf("冷却后应直接用可用那把: %v", err)
	}
	if requests != 3 {
		t.Fatalf("被拒绝的 Key 应被跳过，实际请求 %d 次", requests)
	}

	states := client.CredentialStates()
	require.Len(t, states, 2)
	assert.False(t, states[0].Usable, "被拒绝的槽位要报冷却中")
	assert.Equal(t, engine.FailureInvalidCredential, states[0].Kind)
	assert.True(t, states[1].Usable)
}

// 冷却记忆可注入：装配方把上一版的记忆传进来，新客户端就知道哪把 Key 刚坏过。
func TestInjectedMemoryIsHonoured(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Query().Get("apikey") == "secret-1" {
			writeJSON(t, w, `{"code":9999,"msg":"apikey不合法","data":null,"success":false}`)
			return
		}
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[],"totalCount":0},"success":true}`)
	}))
	defer server.Close()

	memory := credpool.NewMemory(credpool.MemoryOptions{})
	first := NewClient(Config{
		Enabled: true, BaseURL: server.URL, Timeout: DefaultTimeout,
		Keys:   []Key{key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2")},
		Memory: memory,
	})
	dimension, _ := ParseDimension("B1")
	require.NoError(t, func() error {
		_, err := first.Fetch(context.Background(), "entid", dimension)
		return err
	}())
	require.False(t, memory.Usable("fengniao", "fengniao#0", "", time.Now()), "失败的槽位应记在共享记忆里")

	second := NewClient(Config{
		Enabled: true, BaseURL: server.URL, Timeout: DefaultTimeout,
		Keys:   []Key{key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2")},
		Memory: memory,
	})
	before := requests
	if _, err := second.Fetch(context.Background(), "entid", dimension); err != nil {
		t.Fatalf("沿用记忆的客户端应直接用可用那把: %v", err)
	}
	assert.Equal(t, before+1, requests, "被记过冷却的 Key 不该在同一个进程里再试")
}

// 上限用尽（账号级）后换下一把：上游明确说了"这把不能用了"，游标据此轮换。
func TestQuotaExhaustedRotatesToNextSlot(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Query().Get("apikey") == "secret-1" {
			writeJSON(t, w, `{"code":9999,"msg":"访问已达上限","data":null,"success":false}`)
			return
		}
		writeJSON(t, w, `{"code":20000,"msg":"成功","data":{"apiData":[],"totalCount":0},"success":true}`)
	}))
	defer server.Close()

	client := newTestClient(t, server, key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2"))
	dimension, _ := ParseDimension("B1")
	if _, err := client.Fetch(context.Background(), "entid", dimension); err != nil {
		t.Fatalf("额度耗尽应换下一把: %v", err)
	}
	assert.Equal(t, 2, requests)

	states := client.CredentialStates()
	require.Len(t, states, 2)
	assert.Equal(t, engine.FailureQuotaExhausted, states[0].Kind)
}

// 限流是账号级的：换同账号的另一把 Key 不增额度，所以不换，只记住这段时间别再撞。
func TestRateLimitedDoesNotRotateButIsRemembered(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusTooManyRequests)
		writeJSON(t, w, `{"code":429,"msg":"too many requests","data":null,"success":false}`)
	}))
	defer server.Close()

	client := NewClient(Config{
		Enabled: true, BaseURL: server.URL, Timeout: DefaultTimeout,
		Keys: []Key{key("fengniao#0", "secret-1"), key("fengniao#1", "secret-2")},
	})
	dimension, _ := ParseDimension("B1")
	if _, err := client.Fetch(context.Background(), "entid", dimension); err == nil {
		t.Fatal("限流应报错")
	}
	assert.Equal(t, 1, requests, "限流不换 Key")

	states := client.CredentialStates()
	require.Len(t, states, 2)
	assert.Equal(t, engine.FailureRateLimited, states[0].Kind)
	assert.False(t, states[0].Usable)
	assert.True(t, states[1].Usable, "别的槽位没被牵连")
}
