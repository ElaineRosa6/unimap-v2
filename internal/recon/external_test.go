package recon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 默认可关闭：没打开配置时连一次请求都不发。
func TestCertificateTransparencySourceIsOffByDefault(t *testing.T) {
	source := &CertificateTransparencySource{}
	assert.False(t, source.Enabled())
	_, err := source.Lookup(context.Background(), "qq.com")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled")
	assert.Contains(t, source.Caveat(), "discloses the seed domain")
}

// 打开之后按文档的 JSON 形态解析：多行 name_value、通配符前缀、根域名之外的
// 名字都要处理；请求里只有自己的 User-Agent，没有任何会话或凭据。
func TestCertificateTransparencySourceParsesUpstreamShape(t *testing.T) {
	var sawCredentialHeader bool
	var sawUserAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			sawCredentialHeader = true
		}
		sawUserAgent = r.Header.Get("User-Agent")
		assert.Equal(t, "%.qq.com", r.URL.Query().Get("q"))
		assert.Equal(t, "json", r.URL.Query().Get("output"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
		  {"name_value": "www.qq.com\n*.api.qq.com"},
		  {"name_value": "other.example.com"},
		  {"name_value": "qq.com"}
		]`))
	}))
	defer server.Close()

	source := &CertificateTransparencySource{BaseURL: server.URL, EnabledFlag: true}
	names, err := source.Lookup(context.Background(), "qq.com")
	require.NoError(t, err)
	assert.Equal(t, []string{"www.qq.com", "api.qq.com", "qq.com"}, names)
	assert.False(t, sawCredentialHeader, "第三方来源不带任何会话或凭据")
	assert.Contains(t, sawUserAgent, "unimap")
}

// 单次返回的名字有上限：大集团的证书条目可能上万条。
func TestCertificateTransparencySourceCapsNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"name_value": "a.qq.com\nb.qq.com\nc.qq.com"}]`))
	}))
	defer server.Close()

	source := &CertificateTransparencySource{BaseURL: server.URL, EnabledFlag: true, MaxNames: 2}
	names, err := source.Lookup(context.Background(), "qq.com")
	require.NoError(t, err)
	assert.Equal(t, []string{"a.qq.com", "b.qq.com"}, names)
}

// 上游失败与报文不认识都要报错，不能返回"零条"。
func TestCertificateTransparencySourceReportsUpstreamProblems(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("try later"))
	}))
	defer failing.Close()

	source := &CertificateTransparencySource{BaseURL: failing.URL, EnabledFlag: true}
	_, err := source.Lookup(context.Background(), "qq.com")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "503")

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer broken.Close()

	source = &CertificateTransparencySource{BaseURL: broken.URL, EnabledFlag: true}
	_, err = source.Lookup(context.Background(), "qq.com")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "JSON")
}

// TestCertificateTransparencySourceTimeoutIsConfigurable 用真实计时证明
// recon.external_sources.crt_sh.timeout_seconds 管住了单次查询：配 200 毫秒时，
// 一个拖 5 秒的上游必须在 200 毫秒左右被放弃。少了这一条，这个超时就是写死的
// 30 秒——crt.sh 高峰期卡住时会连累整轮实体扩展。
func TestCertificateTransparencySourceTimeoutIsConfigurable(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Second)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer slow.Close()

	source := &CertificateTransparencySource{BaseURL: slow.URL, EnabledFlag: true, Timeout: 200 * time.Millisecond}

	start := time.Now()
	_, err := source.Lookup(context.Background(), "qq.com")
	elapsed := time.Since(start)

	require.Error(t, err, "上游比配置的超时慢，这次查询必须失败")
	assert.Less(t, elapsed, 2*time.Second,
		"应在配置的 200 毫秒附近放弃，实际用了 %v", elapsed)
}

// TestCertificateTransparencySourceTimeoutFallsBackToBuiltin 是对照：没配时用
// 内置默认值，一个很快响应的上游应当正常拿到名字。这条守住"0 表示用默认值"
// 而不是"立刻超时"。
func TestCertificateTransparencySourceTimeoutFallsBackToBuiltin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name_value":"a.qq.com"}]`))
	}))
	defer server.Close()

	source := &CertificateTransparencySource{BaseURL: server.URL, EnabledFlag: true}
	names, err := source.Lookup(context.Background(), "qq.com")

	require.NoError(t, err)
	assert.Equal(t, []string{"a.qq.com"}, names)
}
