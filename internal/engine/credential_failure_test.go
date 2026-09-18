package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requireCredentialError(t *testing.T, err error) *CredentialError {
	t.Helper()
	require.Error(t, err)
	var classified *CredentialError
	require.True(t, errors.As(err, &classified), "错误 %v 不是分类错误", err)
	return classified
}

// 401/403/429 在不同供应商那里不是一个意思，所以分类表要写清楚各自的含义：
// 只有"这把凭据被拒绝 / 被限流 / 没额度了"才允许换 Key。
func TestSearchFailureClassifiesHTTPStatus(t *testing.T) {
	tests := []struct {
		status int
		want   CredentialFailureKind
	}{
		{401, FailureInvalidCredential},
		{402, FailureQuotaExhausted},
		{403, FailureForbidden},
		{407, FailureInvalidCredential},
		{408, FailureRateLimited},
		{425, FailureRateLimited},
		{429, FailureRateLimited},
		{500, FailureUpstream},
		{503, FailureUpstream},
		{400, FailureUpstream},
		{404, FailureUpstream},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("http_%d", tc.status), func(t *testing.T) {
			classified := SearchFailure("fofa", tc.status, "", nil)
			assert.Equal(t, tc.want, classified.Kind)
			assert.Equal(t, tc.status, classified.Status)
		})
	}
}

// 上游把失败写在 200 响应里时（FOFA 的 error/errmsg），只能靠它自己的措辞判断；
// 认不出来的措辞一律算上游问题，不换 Key。
func TestSearchFailureFallsBackToUpstreamMessage(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    CredentialFailureKind
	}{
		{"invalid key", "API key 无效", FailureInvalidCredential},
		{"english invalid key", "Invalid API Key", FailureInvalidCredential},
		{"expired session", "登录已失效，请重新登录", FailureInvalidCredential},
		{"rate limited", "请求过于频繁，请稍后再试", FailureRateLimited},
		{"quota", "账户额度不足", FailureQuotaExhausted},
		{"permission", "当前账号权限不足", FailureForbidden},
		{"unrecognised", "query syntax error near 'and'", FailureUpstream},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, SearchFailure("hunter", 200, tc.message, nil).Kind)
			assert.Equal(t, tc.want, BusinessFailure("hunter", tc.message).Kind)
		})
	}
}

// 状态码已经给出结论时，一句含糊的 errmsg 不能推翻它。
func TestSearchFailureKeepsStatusVerdictOverMessage(t *testing.T) {
	classified := SearchFailure("fofa", 403, "请检查您的 api key 是否正确", nil)
	assert.Equal(t, FailureForbidden, classified.Kind, "403 是权限问题，不能因为消息里提到 key 就当成失效 Key")
}

func TestSearchFailureTreatsBareTransportErrorAsNetwork(t *testing.T) {
	cause := errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	classified := SearchFailure("fofa", 0, "", cause)
	assert.Equal(t, FailureNetwork, classified.Kind)
	assert.Equal(t, 0, classified.Status)
	assert.ErrorIs(t, classified, cause, "原始错误必须还能被 errors.Is 找到")
}

func TestAnotherMemberMayHelpOnlyForCredentialScopedFailures(t *testing.T) {
	rotatable := []CredentialFailureKind{FailureInvalidCredential, FailureRateLimited, FailureQuotaExhausted}
	notRotatable := []CredentialFailureKind{FailureForbidden, FailureUpstream, FailureNetwork}
	for _, kind := range rotatable {
		assert.True(t, (&CredentialError{Kind: kind}).AnotherMemberMayHelp(), "%s 应该允许换 Key", kind)
	}
	for _, kind := range notRotatable {
		assert.False(t, (&CredentialError{Kind: kind}).AnotherMemberMayHelp(), "%s 不该换 Key", kind)
	}
	var missing *CredentialError
	assert.False(t, missing.AnotherMemberMayHelp())
}

// Attribute 只加名字，不改原对象：同一个错误可能被多个成员复用，改坏了会让
// 错误归属串台。
func TestCredentialErrorAttributeKeepsOriginalIntact(t *testing.T) {
	original := SearchFailure("fofa", 401, "invalid key", nil)
	attributed := original.Attribute("fofa#1")
	assert.Empty(t, original.CredentialID)
	assert.Equal(t, "fofa#1", attributed.CredentialID)
	assert.Contains(t, attributed.Error(), "fofa[fofa#1]: invalid_credential (http 401)")
	assert.Contains(t, attributed.Error(), "invalid key")
}

func TestClassifyCredentialFailureHandlesCancellationAndUnknowns(t *testing.T) {
	assert.Nil(t, ClassifyCredentialFailure("fofa", nil))
	assert.Nil(t, ClassifyCredentialFailure("fofa", fmt.Errorf("wrapped: %w", context.Canceled)))
	assert.Nil(t, ClassifyCredentialFailure("fofa", context.DeadlineExceeded))

	already := SearchFailure("fofa", 429, "", nil)
	assert.Same(t, already, ClassifyCredentialFailure("fofa", fmt.Errorf("wrapped: %w", already)))

	classified := ClassifyCredentialFailure("fofa", &net.OpError{Op: "dial", Err: errors.New("no route to host")})
	require.NotNil(t, classified)
	assert.Equal(t, FailureNetwork, classified.Kind)

	classified = ClassifyCredentialFailure("fofa", errors.New("garbage response"))
	require.NotNil(t, classified)
	assert.Equal(t, FailureUpstream, classified.Kind)
}

// 供应商自己的编号不是 HTTP 状态码：Hunter 的 1001、ZoomEye 的 60101 不能被当成
// 状态码去猜结论，否则会凭空造出一个上游从没给过的判断。
func TestStatusFromCodeKeepsVendorCodesOutOfHTTPRange(t *testing.T) {
	assert.Equal(t, 401, statusFromCode(401))
	assert.Equal(t, 503, statusFromCode(503))
	assert.Equal(t, 0, statusFromCode(1001))
	assert.Equal(t, 0, statusFromCode(60000))
	assert.Equal(t, 0, statusFromCode(0))
}

func TestFofaSearchClassifiesRejectedKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, `{"error":true,"errmsg":"API key 无效"}`)
	}))
	defer server.Close()

	classified := requireCredentialError(t, searchFofa(t, server.URL))
	assert.Equal(t, FailureInvalidCredential, classified.Kind)
	assert.Equal(t, http.StatusUnauthorized, classified.Status)
}

func TestFofaBusinessErrorClassifiesInvalidKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"error":true,"errmsg":"API key 无效"}`)
	}))
	defer server.Close()

	classified := requireCredentialError(t, searchFofa(t, server.URL))
	assert.Equal(t, FailureInvalidCredential, classified.Kind)
}

func searchFofa(t *testing.T, baseURL string) error {
	t.Helper()
	adapter := NewFofaAdapterWithBaseURL("test-key", "user@example.test", baseURL)
	_, err := adapter.Search(context.Background(), `title="login"`, SearchOptions{PageSize: 1})
	return err
}

func TestHunterBusinessCodeClassifiesInvalidKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":401,"message":"APIKEY 错误"}`)
	}))
	defer server.Close()

	adapter := NewHunterAdapter("test-key")
	adapter.baseURL = server.URL
	_, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, SearchOptions{PageSize: 1})
	classified := requireCredentialError(t, err)
	assert.Equal(t, FailureInvalidCredential, classified.Kind)
}

func TestQuakeBusinessCodeClassifiesInvalidKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":"401","message":"token 无效"}`)
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL
	_, err := adapter.Search(context.Background(), `ip:"127.0.0.1"`, SearchOptions{PageSize: 1})
	classified := requireCredentialError(t, err)
	assert.Equal(t, FailureInvalidCredential, classified.Kind)
}

func TestZoomEyeForbiddenIsNotAnInvalidKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, `{"code":403,"message":"forbidden"}`)
	}))
	defer server.Close()

	adapter := NewZoomEyeAdapter("test-key")
	adapter.baseURL = server.URL
	_, err := adapter.Search(context.Background(), `ip:"203.0.113.1"`, SearchOptions{PageSize: 1})
	classified := requireCredentialError(t, err)
	assert.Equal(t, FailureForbidden, classified.Kind)
}

func TestShodanUnavailableIsUpstreamNotCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeJSON(w, `{"error":"unavailable"}`)
	}))
	defer server.Close()

	adapter := NewShodanAdapter("test-key")
	adapter.baseURL = server.URL
	// 认证检查在同一个 503 上也会失败；这里单独验证搜索路径的分类。
	adapter.authed = true
	_, err := adapter.Search(context.Background(), "apache", SearchOptions{PageSize: 1})
	classified := requireCredentialError(t, err)
	assert.Equal(t, FailureUpstream, classified.Kind)
}

// 认证检查失败也要带上状态码：401 说明这把 Key 不认（可以换），503 说明上游现在
// 不行（换 Key 只会把同一个故障再撞一遍）。
func TestShodanAuthenticateClassifiesRejectionAndOutage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   CredentialFailureKind
	}{
		{"rejected key", http.StatusUnauthorized, FailureInvalidCredential},
		{"upstream outage", http.StatusServiceUnavailable, FailureUpstream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				writeJSON(w, `{"error":"nope"}`)
			}))
			defer server.Close()

			adapter := NewShodanAdapter("test-key")
			adapter.baseURL = server.URL
			classified := requireCredentialError(t, adapter.Authenticate(context.Background()))
			assert.Equal(t, tc.want, classified.Kind)
		})
	}
}

// 到不了上游的调用证明不了任何关于凭据的事情。
func TestFofaSearchNetworkErrorIsNotACredentialVerdict(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	baseURL := server.URL
	server.Close()

	classified := requireCredentialError(t, searchFofa(t, baseURL))
	assert.Equal(t, FailureNetwork, classified.Kind)
}

// Quake 的配额接口在非 200 时响应的余额字段是空的；过去不看状态码会把 503 读成
// remain=0，再被上层当成"额度耗尽"。
func TestQuakeQuotaNonOKReportsUnknownInsteadOfZero(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeJSON(w, `{"code":503,"message":"service unavailable"}`)
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL
	quota, err := adapter.GetQuota(context.Background())
	require.Error(t, err)
	assert.Nil(t, quota)
	classified := requireCredentialError(t, err)
	assert.False(t, classified.AnotherMemberMayHelp(), "上游故障不该触发换 Key")
}

func TestQuakeQuotaBusinessErrorIsClassified(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":401,"message":"token 无效"}`)
	}))
	defer server.Close()

	adapter := NewQuakeAdapter("test-key")
	adapter.baseURL = server.URL
	_, err := adapter.GetQuota(context.Background())
	classified := requireCredentialError(t, err)
	assert.Equal(t, FailureInvalidCredential, classified.Kind)
}
