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

	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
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
