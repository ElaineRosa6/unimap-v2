package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeJSON 让 resty 有依据把响应体解析进结构体。
func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

// F4 回归：FOFA 的配额接口返回 503 时，过去不检查 HTTP 状态，响应体被解析成
// fcoin=0，查询管线再把这个零值短路成"额度耗尽"。现在必须报错表示余额未知。
func TestFofaQuotaReportsUnknownInsteadOfZeroOnNonOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeJSON(w, `{"error":true,"errmsg":"service unavailable"}`)
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("key", "", server.URL)
	require.NoError(t, adapter.Authenticate(context.Background()))

	quota, err := adapter.GetQuota(context.Background())
	require.Error(t, err, "拿不到余额时必须报错，而不是回一个零余额")
	assert.Nil(t, quota)
}

func TestFofaQuotaMarksReportedBalanceAsKnown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"error":false,"fcoin":7}`)
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("key", "", server.URL)
	require.NoError(t, adapter.Authenticate(context.Background()))

	quota, err := adapter.GetQuota(context.Background())
	require.NoError(t, err)
	require.NotNil(t, quota)
	assert.True(t, quota.BalanceKnown, "上游确实报了余额，必须标记为已知")
	assert.Equal(t, float64(7), quota.APIKeyBalance)
}

// 同一类问题：Shodan 过去在非 200 时返回"零余额 + 无错误"，等于把上游故障
// 说成额度耗尽。
func TestShodanQuotaReportsUnknownOnNonOK(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 { // 第一次是 Authenticate
			writeJSON(w, `{"plan":"free","query_credits":5}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		writeJSON(w, `{"error":"unavailable"}`)
	}))
	defer server.Close()

	adapter := NewShodanAdapter("key")
	adapter.baseURL = server.URL
	require.NoError(t, adapter.Authenticate(context.Background()))

	quota, err := adapter.GetQuota(context.Background())
	require.Error(t, err)
	assert.Nil(t, quota)
}

func TestShodanQuotaMarksReportedBalanceAsKnown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"plan":"free","query_credits":5}`)
	}))
	defer server.Close()

	adapter := NewShodanAdapter("key")
	adapter.baseURL = server.URL
	require.NoError(t, adapter.Authenticate(context.Background()))

	quota, err := adapter.GetQuota(context.Background())
	require.NoError(t, err)
	require.NotNil(t, quota)
	assert.True(t, quota.BalanceKnown)
	assert.Equal(t, float64(5), quota.APIKeyBalance)
}

// 没有配置凭据的本地状态也不是"已确认的零余额"。
func TestUnauthenticatedQuotaIsNotAKnownZeroBalance(t *testing.T) {
	quota, err := NewFofaAdapter("", "").GetQuota(context.Background())
	require.NoError(t, err)
	require.NotNil(t, quota)

	assert.False(t, quota.HasAPIKey)
	assert.False(t, quota.BalanceKnown, "没有查询过余额就不能声称余额已知")
}
