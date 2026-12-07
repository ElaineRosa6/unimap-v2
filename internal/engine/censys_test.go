package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// censysUpstream 是一个假 Censys 上游：它按"档位"决定搜索端点是否可用，并把
// 每个端点的调用次数记下来，好让测试断言"档位不支持时到底有没有发出查询"。
type censysUpstream struct {
	tier string // "free" 或 "starter"
	// token 是唯一被接受的 Bearer 值；空串表示不校验。
	token      string
	searchBody string
	lookupBody string
	calls      int
}

func (u *censysUpstream) handle(w http.ResponseWriter, r *http.Request) {
	u.calls++
	if u.token != "" && r.Header.Get("Authorization") != "Bearer "+u.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Authorization token is invalid"}`))
		return
	}
	switch {
	case strings.HasPrefix(r.URL.Path, censysSearchPath):
		if u.tier == "free" {
			w.WriteHeader(http.StatusForbidden)
			body := u.searchBody
			if body == "" {
				body = `{"detail":"This endpoint requires an organization ID for API access. Free users can only access the asset lookup endpoint.","status":403,"title":"Forbidden"}`
			}
			_, _ = w.Write([]byte(body))
			return
		}
		body := u.searchBody
		if body == "" {
			body = censysSearchFixture
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	case strings.HasPrefix(r.URL.Path, censysAssetPath):
		body := u.lookupBody
		if body == "" {
			body = censysHostFixture
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newCensysUpstream(t *testing.T, upstream *censysUpstream) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(upstream.handle))
	t.Cleanup(server.Close)
	return server
}

// censysSearchFixture 是 v3 搜索响应的形状：result.hits 是命中数组，result.total
// 是总数。搜索端点在本机 Free 档下返回 403，所以外层字段名是按官方文档与 v1 适配器
// 推断的（见 censysSearchResponse 的注释）；命中的内部形状照 2026-09-19 实测的
// 主机报文写。
const censysSearchFixture = `{
  "result": {
    "hits": [
      {
        "ip": "203.0.113.10",
        "service_count": 1,
        "last_updated_at": "2026-09-19T10:00:00Z",
        "location": {"country": "United States", "country_code": "US", "city": "Ashburn", "province": "Virginia"},
        "autonomous_system": {"asn": 64500, "name": "EXAMPLE-AS"},
        "dns": {"names": ["web.example.test"]},
        "services": [
          {"port": 443, "protocol": "HTTPS", "transport_protocol": "tcp", "scan_time": "2026-09-19T09:00:00Z",
           "endpoints": [{"hostname": "web.example.test", "port": 443, "path": "/",
             "endpoint_type": "HTTP", "transport_protocol": "tcp", "scan_time": "2026-09-19T09:00:00Z",
             "http": {"uri": "https://web.example.test/", "protocol": "HTTP/1.1",
               "status_code": 200, "status_reason": "OK", "html_title": "Example",
               "html_tags": ["<TITLE>Example</TITLE>"],
               "headers": {"Server": {"headers": ["nginx"]}, "Content-Type": {"headers": ["text/html; charset=UTF-8"]}}}}],
           "tls": {"certificates": {"leaf": {"subject": {"common_name": "web.example.test"}, "issuer": {"common_name": "Example CA"}, "fingerprint_sha256": "abc123"}}}}
        ]
      }
    ],
    "total": 1,
    "next_page_token": "tok-next"
  }
}`

// censysHostFixture 是 v3 单资产响应的形状：{"result":{"resource":{...}}}，逐字段
// 照 2026-09-19 对 8.8.8.8 的实测报文（含同一个 53 端口上的 udp/tcp 两条服务）。
const censysHostFixture = `{
  "result": {
    "resource": {
      "ip": "8.8.8.8",
      "service_count": 3,
      "location": {"country": "United States", "country_code": "US", "city": "Mountain View", "province": "California"},
      "autonomous_system": {"asn": 15169, "name": "GOOGLE", "description": "GOOGLE - Google LLC", "country_code": "US"},
      "dns": {"names": ["dns.google"]},
      "services": [
        {"port": 53, "protocol": "DNS", "transport_protocol": "udp", "scan_time": "2026-09-19T10:34:05Z"},
        {"port": 53, "protocol": "DNS", "transport_protocol": "tcp", "scan_time": "2026-09-19T10:34:05Z"},
        {"port": 443, "protocol": "HTTPS", "transport_protocol": "tcp", "scan_time": "2026-09-19T10:34:05Z",
         "endpoints": [{"hostname": "8.8.8.8", "port": 443, "path": "/", "endpoint_type": "HTTP",
           "transport_protocol": "tcp", "scan_time": "2026-09-19T10:34:05Z",
           "http": {"uri": "https://8.8.8.8/", "protocol": "HTTP/1.1", "status_code": 302, "status_reason": "Found",
             "html_tags": ["<TITLE>302 Moved</TITLE>", "<meta http-equiv=\"content-type\" content=\"text/html;charset=utf-8\">"],
             "headers": {"Location": {"headers": ["https://dns.google/"]}, "Server": {"headers": ["HTTP server (unknown)"]}}}}]}
      ]
    }
  }
}`

// Free 档的搜索被拒必须报成"档位不支持"，而不是"没搜到"。
func TestCensysFreeTierReportsSearchUnavailableNotEmptyResult(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	require.NoError(t, adapter.Authenticate(context.Background()))

	result, err := adapter.Search(context.Background(), "host.ip = 8.8.8.8", SearchOptions{})
	require.Error(t, err, "档位不支持时不能返回空结果")
	assert.Nil(t, result)
	message := err.Error()
	assert.Contains(t, message, "search is unavailable")
	assert.Contains(t, message, "requires an organization ID", "要把上游原话带给使用者")
	assert.Contains(t, message, "never sent", "要说清这次查询根本没发出去")

	probe := adapter.Probe()
	assert.True(t, probe.Probed)
	assert.False(t, probe.SearchAvailable)
	assert.False(t, probe.ProbedAt.IsZero())
}

// 档位结论按凭据 id 记：换一把 Starter 档的 Key 要重新探测，不能被上一把的
// Free 结论带偏。
func TestCensysTierMemoryIsPerCredential(t *testing.T) {
	ResetCensysTierMemory()
	freeUpstream := &censysUpstream{tier: "free", token: "censys_free_pat"}
	freeServer := newCensysUpstream(t, freeUpstream)
	free := NewCensysAdapterWithBaseURL("censys_free_pat", freeServer.URL)
	free.SetCredentialID("censys#free")
	_, err := free.Search(context.Background(), "host.ip = 1.1.1.1", SearchOptions{})
	require.Error(t, err)

	starterUpstream := &censysUpstream{tier: "starter", token: "censys_starter_pat"}
	starterServer := newCensysUpstream(t, starterUpstream)
	starter := NewCensysAdapterWithBaseURL("censys_starter_pat", starterServer.URL)
	starter.SetCredentialID("censys#starter")

	result, err := starter.Search(context.Background(), "host.ip = 203.0.113.10", SearchOptions{})
	require.NoError(t, err, "另一把凭据要重新探测，而不是继承 Free 档的结论")
	require.Len(t, result.Assets, 1)
	assert.True(t, starter.Probe().SearchAvailable)
	assert.False(t, free.Probe().SearchAvailable, "Free 槽位的结论不受影响")
}

// 同一个槽位被拒过之后，后续搜索直接报"档位不支持"，不再白跑一次上游请求。
func TestCensysFreeTierSkipsFurtherSearchRequests(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	adapter.SetCredentialID("censys#cached")

	_, err := adapter.Search(context.Background(), "host.ip = 8.8.8.8", SearchOptions{})
	require.Error(t, err)
	before := upstream.calls

	_, err = adapter.Search(context.Background(), "host.ip = 8.8.4.4", SearchOptions{})
	require.Error(t, err)
	assert.Equal(t, before, upstream.calls, "记住的档位结论应该拦住第二次请求")
}

// Starter 档的搜索要真的解析出资产：一条服务一条资产，主机级信息并入每条。
func TestCensysSearchParsesAssets(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "starter", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	adapter.SetCredentialID("censys#starter")

	result, err := adapter.Search(context.Background(), `host.services: (protocol = "HTTPS")`, SearchOptions{PageSize: 10})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	asset := result.Assets[0]
	assert.Equal(t, "203.0.113.10", asset.IP)
	assert.Equal(t, 443, asset.Port)
	assert.Equal(t, "HTTPS", asset.Protocol)
	assert.Equal(t, "Example", asset.Title)
	assert.Equal(t, "nginx", asset.Server)
	assert.Equal(t, "censys", asset.Source)
	assert.Equal(t, "US", asset.Extra["country_code"])
	assert.Equal(t, "64500", asset.Extra["asn"])
	assert.Equal(t, "censys#starter", asset.Extra["credential_id"])
	assert.Equal(t, 10, result.Pagination.PageSize)
	assert.Equal(t, 1, result.Pagination.UpstreamTotal)
}

// 按 IP 查资产是 Free 档唯一能做的事，必须能用，且一条服务一条资产。
func TestCensysLookupReturnsServicesAsAssets(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	adapter.SetCredentialID("censys#free")

	result, err := adapter.Lookup(context.Background(), "8.8.8.8")
	require.NoError(t, err)
	require.Len(t, result.Assets, 3, "三个服务三条资产")
	assert.Equal(t, 53, result.Assets[0].Port, "按端口排序")
	assert.Equal(t, 53, result.Assets[1].Port)
	assert.Equal(t, 443, result.Assets[2].Port)
	assert.Equal(t, "302 Moved", result.Assets[2].Title, "非 200 页面没有 html_title，标题要从 html_tags 里取")
	assert.Equal(t, "HTTP server (unknown)", result.Assets[2].Server)
	assert.Equal(t, "8.8.8.8", result.Assets[0].IP)
	assert.Equal(t, "dns.google", result.Assets[0].Extra["host"])
	// 实测的 8.8.8.8 在 53 上有 udp 与 tcp 两条服务：资产 ID 必须区分开，否则
	// 去重会把其中一条吃掉。
	assert.Equal(t, "8.8.8.8:53/udp", result.Assets[0].ID)
	assert.Equal(t, "8.8.8.8:53/tcp", result.Assets[1].ID)
	assert.NotEqual(t, result.Assets[0].ID, result.Assets[1].ID)
}

// 实测里 protocol 可能是 "UNKNOWN"（8.8.8.8 的 443/quic 那条），这时用传输层
// 协议顶上，并把传输协议写进资产 ID。
func TestCensysUnknownProtocolFallsBackToTransport(t *testing.T) {
	ResetCensysTierMemory()
	body := `{"result":{"resource":{"ip":"203.0.113.9","services":[
	  {"port":443,"protocol":"UNKNOWN","transport_protocol":"quic","scan_time":"2026-09-19T10:00:00Z"}
	]}}}`
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat", lookupBody: body}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)

	result, err := adapter.Lookup(context.Background(), "203.0.113.9")
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	assert.Equal(t, "QUIC", result.Assets[0].Protocol)
	assert.Equal(t, "203.0.113.9:443/quic", result.Assets[0].ID)
}

// 服务级信息进 extra：本地声明的字段（协议、扫描时间、证书）在，上游新增的字段
// 也要在（放进 unknown），但整段 HTML body 不跟着进来。
func TestCensysServiceDetailKeepsDeclaredAndUnknownFields(t *testing.T) {
	ResetCensysTierMemory()
	body := `{"result":{"resource":{"ip":"198.51.100.7","services":[
	  {"port":8443,"protocol":"HTTPS","transport_protocol":"tcp","scan_time":"2026-09-19T10:00:00Z",
	   "raw_key":{"nested":1},"endpoints":[{"http":{"body":"<html>...</html>","headers":{"server":{"headers":["openresty"]}},"html_tags":["<TITLE>Admin</TITLE>"]}}]}
	]}}}`
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat", lookupBody: body}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)

	result, err := adapter.Lookup(context.Background(), "198.51.100.7")
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	asset := result.Assets[0]
	assert.Equal(t, "Admin", asset.Title)
	assert.Equal(t, "openresty", asset.Server, "响应头的键大小写由上游决定")

	detail, ok := asset.Extra["censys_service"].(map[string]interface{})
	require.True(t, ok, "服务级信息要放进 censys_service")
	assert.Equal(t, "HTTPS", detail["protocol"])
	assert.Equal(t, "tcp", detail["transport_protocol"])
	assert.Equal(t, "2026-09-19T10:00:00Z", detail["scan_time"])
	unknown, ok := detail["unknown"].(map[string]json.RawMessage)
	require.True(t, ok, "未声明的上游字段要留在 unknown 里")
	assert.Contains(t, string(unknown["raw_key"]), "nested")

	encoded, err := json.Marshal(asset.Extra["censys_service"])
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "html", "整段 HTML body 不该跟着进 extra")
	assert.Contains(t, string(encoded), "raw_key")
}

// 上游明确拒绝凭据时给的是凭据级失败（401），不能被当成"档位问题"吞掉。
func TestCensysInvalidTokenIsCredentialFailure(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "starter", token: "censys_good_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_bad_pat", server.URL)

	_, err := adapter.Search(context.Background(), "host.ip = 8.8.8.8", SearchOptions{})
	require.Error(t, err)
	failed := ClassifyCredentialFailure("censys", err)
	require.NotNil(t, failed)
	assert.Equal(t, FailureInvalidCredential, failed.Kind)
	assert.True(t, failed.AnotherMemberMayHelp(), "换一把 Key 可能有用")
}

// 能力表要跟着档位走：搜索不可用时不能说"支持这些搜索字段"。
func TestCensysCapabilitiesReflectTier(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	adapter.SetCredentialID("censys#caps")

	before := adapter.Capabilities()
	assert.Contains(t, before.SupportedFields, "host.services.port", "还没探测过时按完整能力描述")

	_, err := adapter.Search(context.Background(), "host.ip = 8.8.8.8", SearchOptions{})
	require.Error(t, err)

	after := adapter.Capabilities()
	assert.Equal(t, []string{"host.ip"}, after.SupportedFields)
	assert.Contains(t, after.QuerySyntax.Notes, "不提供搜索端点")
	assert.Contains(t, after.QuerySyntax.Notes, "不要")
	for _, sheet := range []QuerySyntaxInfo{before.QuerySyntax, after.QuerySyntax} {
		assert.NotEmpty(t, sheet.Operators)
		assert.NotEmpty(t, sheet.FieldFormat)
		assert.NotEmpty(t, sheet.Quoting)
		assert.NotEmpty(t, sheet.ExampleSimple)
		assert.NotEmpty(t, sheet.ExampleCombined)
		assert.NotEmpty(t, sheet.ExampleComplex)
		assert.NotEmpty(t, sheet.Notes)
		assert.NotEmpty(t, sheet.Provenance)
	}
	// 来源标注要说清哪条路实测过、哪条没有：探测出搜索不可用之后，CenQL 这张表
	// 一条都没走过，不能让"按 IP 实测过"这句话继续单独收尾。
	assert.Contains(t, after.QuerySyntax.Provenance, "没有真实报文")
	assert.Contains(t, after.QuerySyntax.Provenance, "CenQL 一条都没走过")
}

// 额度没有稳定的上游端点：如实报"未知"，不编一个数字。
func TestCensysQuotaReportsUnknownWithoutInventingNumbers(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "starter", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)

	status, err := adapter.GetQuota(context.Background())
	require.NoError(t, err)
	assert.True(t, status.HasAPIKey)
	assert.False(t, status.BalanceKnown)
	assert.Zero(t, status.APIKeyBalance)
	assert.Zero(t, upstream.calls, "查额度不该顺手打一次上游")
}

// 档位探测的记忆是包级状态，用例之间必须能重置，否则上一条用例会把下一条带偏。
func TestCensysTierMemoryResets(t *testing.T) {
	ResetCensysTierMemory()
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", "http://127.0.0.1:1")
	adapter.SetCredentialID("censys#reset")
	adapter.markSearchUnavailable([]byte(`{"detail":"requires an organization ID"}`))
	require.False(t, adapter.Probe().SearchAvailable)

	ResetCensysTierMemory()
	assert.True(t, adapter.Probe().SearchAvailable)
	assert.False(t, adapter.Probe().Probed)
}

// 上游响应里出现新字段时不能静默丢掉：服务的原始 JSON 原样留在 extra 里。
func TestCensysKeepsUnknownServiceFields(t *testing.T) {
	ResetCensysTierMemory()
	body := `{"result":{"hits":[{"ip":"198.51.100.7","services":[{"port":8080,"protocol":"HTTP","raw_key":{"nested":1}}]}]}}`
	upstream := &censysUpstream{tier: "starter", token: "censys_test_pat", searchBody: body}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	adapter.SetCredentialID("censys#extra")

	result, err := adapter.Search(context.Background(), "host.ip = 198.51.100.7", SearchOptions{})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)

	encoded, err := json.Marshal(result.Assets[0].Extra["censys_service"])
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "raw_key", "未声明的上游字段要留在 extra 里")
}

// 传一个不是 IP 的目标要当场拒绝，而不是发一个必然 404 的请求。
func TestCensysLookupRejectsNonIP(t *testing.T) {
	ResetCensysTierMemory()
	upstream := &censysUpstream{tier: "free", token: "censys_test_pat"}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)

	_, err := adapter.Lookup(context.Background(), "example.test")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an IP address")
	assert.Zero(t, upstream.calls)
}

// TestCensysPromotesTLSCertificateAndKeepsUnknownFieldsFlat 守住所声明字段之外
// 的键不再被埋进嵌套。precisionTiers 把
// host.services.tls.certificates.leaf.fingerprint_sha256 列为 Censys 的高精度
// 字段（censys.go:72-76），而它在服务级没声明，落在 Unknown 的 tls 对象深处。
//
// 探针实测（2026-10-13）：改造之前 Extra 里只有嵌套的 censys_service，
// tls 是指针、证书指纹在两层以下，correlationFingerprints 一个都取不到。
func TestCensysPromotesTLSCertificateAndKeepsUnknownFieldsFlat(t *testing.T) {
	ResetCensysTierMemory()
	body := `{"result":{"hits":[{"ip":"198.51.100.7","services":[{
		"port":443,"protocol":"HTTPS","service_name":"HTTP",
		"tls":{"certificates":{"leaf":{"fingerprint_sha256":"censys-cert-value","subject":{"cn":"example.com"}}}},
		"raw_key":{"nested":1},
		"upstream_new_field":"flat-value"
	}]}]}}`
	upstream := &censysUpstream{tier: "starter", token: "censys_test_pat", searchBody: body}
	server := newCensysUpstream(t, upstream)
	adapter := NewCensysAdapterWithBaseURL("censys_test_pat", server.URL)
	adapter.SetCredentialID("censys#extra")

	result, err := adapter.Search(context.Background(), "host.ip = 198.51.100.7", SearchOptions{})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	extra := result.Assets[0].Extra

	// 证书指纹从 tls.certificates.leaf.fingerprint_sha256 提成扁平 cert。
	if extra["cert"] != "censys-cert-value" {
		t.Errorf("Extra[cert] = %#v, want censys-cert-value（从 tls.certificates.leaf 提升）", extra["cert"])
	}
	// 未声明的键扁平可见，不再只在 censys_service.unknown 里。
	if extra["upstream_new_field"] != "flat-value" {
		t.Errorf("Extra[upstream_new_field] = %#v, want flat-value", extra["upstream_new_field"])
	}
	if extra["raw_key"] == nil {
		t.Error("Extra[raw_key] 没了：未声明的上游键要扁平并进来")
	}

	// 嵌套的 censys_service 保留，供人工核对；扁平不等于替换。
	if _, ok := extra["censys_service"]; !ok {
		t.Error("Extra[censys_service] 没了：结构化留痕不能丢")
	}
}
