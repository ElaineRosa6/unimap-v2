package v2

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
	"github.com/gorilla/mux"
)

// countingResolver 计数 DNS 查询次数：越限的请求必须在解析之前就被拦下。
type countingResolver struct {
	byHost map[string][]string
	// calls 会被 CheckAll 的并发探测一起加，所以按原子计数。
	calls atomic.Int64
}

func (r *countingResolver) LookupIP(_ context.Context, host string) ([]netip.Addr, error) {
	r.calls.Add(1)
	raw, ok := r.byHost[host]
	if !ok {
		return nil, fmt.Errorf("no such host: %s", host)
	}
	addrs := make([]netip.Addr, 0, len(raw))
	for _, item := range raw {
		addr, err := netip.ParseAddr(item)
		if err != nil {
			continue
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}

func (r *countingResolver) LookupAddr(_ context.Context, _ netip.Addr) ([]string, error) {
	return nil, nil
}

// pageTransport 按 URL 返回预置页面。
type pageTransport struct {
	byURL map[string]string
}

func (t pageTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body, ok := t.byURL[request.URL.String()]
	if !ok {
		return nil, fmt.Errorf("stub 未配置 %s", request.URL)
	}
	header := http.Header{}
	header.Set("Server", "stub/1.0")
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    request,
	}, nil
}

func newReachabilityHandler(resolver *countingResolver, transport http.RoundTripper) http.Handler {
	handler := NewHandler(nil, nil)
	handler.SetReachabilityProber(reachability.NewProber(
		reachability.WithResolver(resolver),
		reachability.WithTransport(transport),
	))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	return router
}

func TestHandleReachabilityCheckReturnsReport(t *testing.T) {
	resolver := &countingResolver{byHost: map[string][]string{
		"sso.example.com":  {"1.1.1.1"},
		"gone.example.com": {},
	}}
	router := newReachabilityHandler(resolver, pageTransport{byURL: map[string]string{
		"https://sso.example.com": `<html><head><title>统一认证中心</title></head><body><input type="password"></body></html>`,
	}})

	req := httptest.NewRequest(http.MethodPost, "/api/v2/reachability/check", strings.NewReader(`{"domains":["sso.example.com","gone.example.com"]}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d：%s", rec.Code, rec.Body.String())
	}

	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Checked  int                   `json:"checked"`
			Counts   map[string]int        `json:"counts"`
			Priority []string              `json:"priority"`
			Results  []reachability.Result `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if !response.Success || response.Data.Checked != 2 {
		t.Fatalf("响应不符合预期：%+v", response)
	}
	if response.Data.Counts["public"] != 1 || response.Data.Counts["unresolved"] != 1 {
		t.Fatalf("分级计数不符合预期：%v", response.Data.Counts)
	}
	if len(response.Data.Results) != 2 {
		t.Fatalf("结果条数应与输入一致：%+v", response.Data.Results)
	}
	// 结果顺序与输入顺序对齐，调用方能直接按位置对上。
	if response.Data.Results[0].Domain != "sso.example.com" || response.Data.Results[0].PageKind != reachability.PageLogin {
		t.Fatalf("第一条结果不符合预期：%+v", response.Data.Results[0])
	}
	if len(response.Data.Priority) != 1 || response.Data.Priority[0] != "sso.example.com" {
		t.Fatalf("优先查看列表不符合预期：%v", response.Data.Priority)
	}
}

func TestHandleReachabilityCheckRejectsEmptyAndOversizedInput(t *testing.T) {
	router := newReachabilityHandler(&countingResolver{byHost: map[string][]string{}}, pageTransport{byURL: map[string]string{}})

	cases := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "空列表", body: `{"domains":[]}`, wantCode: "missing_domains"},
		{name: "只有空白", body: `{"domains":["   "]}`, wantCode: "missing_domains"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v2/reachability/check", strings.NewReader(testCase.body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("期望 400，实际 %d：%s", rec.Code, rec.Body.String())
			}
			var response struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("解析响应失败：%v", err)
			}
			if response.Error.Code != testCase.wantCode {
				t.Fatalf("错误码不符：拿到 %q，期望 %q", response.Error.Code, testCase.wantCode)
			}
		})
	}

	t.Run("越限", func(t *testing.T) {
		resolver := &countingResolver{byHost: map[string][]string{}}
		oversized := newReachabilityHandler(resolver, pageTransport{byURL: map[string]string{}})

		domains := make([]string, 0, reachability.MaxDomains+1)
		for index := 0; index <= reachability.MaxDomains; index++ {
			domains = append(domains, fmt.Sprintf(`"host-%d.example.com"`, index))
		}
		body := `{"domains":[` + strings.Join(domains, ",") + `]}`

		req := httptest.NewRequest(http.MethodPost, "/api/v2/reachability/check", strings.NewReader(body))
		rec := httptest.NewRecorder()
		oversized.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("期望 400，实际 %d：%s", rec.Code, rec.Body.String())
		}
		var response struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatalf("解析响应失败：%v", err)
		}
		if response.Error.Code != "too_many_domains" {
			t.Fatalf("错误码不符：拿到 %q", response.Error.Code)
		}
		if resolver.calls.Load() != 0 {
			t.Fatalf("越限的请求不该发起任何 DNS 查询，实际 %d 次", resolver.calls.Load())
		}
	})
}

// TestHandleReachabilityCheckHonorsConfiguredLimit：域名数上限是 reachability.max_domains
// 配出来的，不是写死的 200。配 2 时第 3 个域名必须在任何 DNS 查询之前被拒。
func TestHandleReachabilityCheckHonorsConfiguredLimit(t *testing.T) {
	resolver := &countingResolver{byHost: map[string][]string{}}
	handler := NewHandler(nil, nil)
	handler.SetReachabilityProber(reachability.NewProber(
		reachability.WithResolver(resolver),
		reachability.WithMaxDomains(2),
	))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	body := `{"domains":["a.example.com","b.example.com","c.example.com"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v2/reachability/check", strings.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var response struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if response.Error.Code != "too_many_domains" {
		t.Fatalf("错误码不符：拿到 %q", response.Error.Code)
	}
	// 越限说明写的是真正生效的那个上限，不是包级默认值。
	if !strings.Contains(response.Error.Message, "limit of 2") {
		t.Fatalf("越限说明应写配置后的上限 2，实际 %q", response.Error.Message)
	}
	if resolver.calls.Load() != 0 {
		t.Fatalf("越限的请求不该发起任何 DNS 查询，实际 %d 次", resolver.calls.Load())
	}
}

// TestSetVerifierOptionsReachesBuiltInVerifier：verifier 段的参数要装到 Handler 内置的
// PortVerifier 上；换过一个假验证器之后不该硬塞（那时类型断言不成立，静默跳过）。
func TestSetVerifierOptionsReachesBuiltInVerifier(t *testing.T) {
	handler := NewHandler(nil, nil)
	handler.SetVerifierOptions(verifier.Options{ConnectTimeout: 3 * time.Second, Concurrency: 9})

	portVerifier, ok := handler.verifier.(*verifier.PortVerifier)
	if !ok {
		t.Fatal("内置验证器应当是 *verifier.PortVerifier")
	}
	if portVerifier.ConnectTimeout != 3*time.Second || portVerifier.Concurrency != 9 {
		t.Fatalf("探测参数没装上：%+v", portVerifier)
	}

	// 换成假验证器之后 SetVerifierOptions 不该 panic，也不该改到别的东西上去。
	handler.SetVerifier(&stubAssetVerifier{})
	handler.SetVerifierOptions(verifier.Options{ConnectTimeout: time.Second})
	if portVerifier.ConnectTimeout != 3*time.Second {
		t.Fatal("假验证器接管后不该再改动内置验证器")
	}
}
