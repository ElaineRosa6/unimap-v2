package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCORSWildcardDoesNotSendCredentials(t *testing.T) {
	handler := corsMiddleware([]string{"*"}, []string{"GET"}, []string{"Content-Type"}, nil, true, 0)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

	req := httptest.NewRequest(http.MethodGet, "/api/v2/health", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("通配应当输出 *，实际 %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("通配 + credentials 是无效组合，不应输出 Allow-Credentials，实际 %q", got)
	}
}

func TestCORSExplicitOriginSendsCredentials(t *testing.T) {
	handler := corsMiddleware([]string{"https://app.example"}, []string{"GET"}, []string{"Content-Type"}, nil, true, 0)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))

	req := httptest.NewRequest(http.MethodGet, "/api/v2/health", nil)
	req.Header.Set("Origin", "https://app.example")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Fatalf("应回显具体 Origin，实际 %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("命中具体 Origin 时应允许凭据，实际 %q", got)
	}
}

// X-Forwarded-For 可被客户端伪造：限流不能被它绕开。
func TestRateLimitIgnoresForwardedFor(t *testing.T) {
	handler := rateLimitMiddleware(1, 60)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	send := func(forwarded string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "203.0.113.9:5555"
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := send(""); code != http.StatusOK {
		t.Fatalf("第一个请求应放行，实际 %d", code)
	}
	if code := send("198.51.100.7"); code != http.StatusTooManyRequests {
		t.Fatalf("伪造 X-Forwarded-For 不应绕过限流，实际 %d", code)
	}
}

func TestMaxBodyMiddlewareRejectsOversizedBody(t *testing.T) {
	handler := maxBodyMiddleware(16)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", 64)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超过上限的请求体应被拒绝，实际 %d", rec.Code)
	}
}
