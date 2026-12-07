package engine

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-resty/resty/v2"
)

// TestEngineAdaptersAcceptHTTPOptions 钉住"每台真实适配器都接收 system.* 下发的
// HTTP 选项"。少一台的后果是那台引擎的 user_agent 与重试次数静默不生效——配置
// 面上写了、实际没走到网线上，比没有这个旋钮更难发现。
func TestEngineAdaptersAcceptHTTPOptions(t *testing.T) {
	adapters := map[string]EngineAdapter{
		"censys":    NewCensysAdapter("test-key"),
		"daydaymap": NewDayDayMapAdapter("test-key"),
		"fofa":      NewFofaAdapter("test-key", "analyst@example.com"),
		"hunter":    NewHunterAdapter("test-key"),
		"quake":     NewQuakeAdapter("test-key"),
		"shodan":    NewShodanAdapter("test-key"),
		"zoomeye":   NewZoomEyeAdapter("test-key"),
	}
	for name, adapter := range adapters {
		if !ApplyHTTPOptions(adapter, HTTPOptions{UserAgent: "probe/1.0", RetryAttempts: 2}) {
			t.Errorf("%s adapter does not implement HTTPOptionsApplier", name)
		}
	}
}

// TestRegistryHTTPOptionsReachUpstream 用一次真实请求证明选项走到了网线上：只断言
// "实现了接口"的话，SetHTTPOptions 内部写错了也不会被发现。
func TestRegistryHTTPOptionsReachUpstream(t *testing.T) {
	tests := []struct {
		name      string
		userAgent string
		want      string
	}{
		{name: "configured value is sent", userAgent: "unimap-probe/2.0", want: "unimap-probe/2.0"},
		{name: "empty value falls back to the built-in one", userAgent: "", want: DefaultUserAgent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			var seen atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen.Store(r.Header.Get("User-Agent"))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
			}))
			defer server.Close()

			adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
			registry := NewEngineRegistry()
			registry.Register("fofa", adapter)
			registry.SetHTTPOptions(HTTPOptions{UserAgent: tc.userAgent})

			// Act
			if err := adapter.Authenticate(context.Background()); err != nil {
				t.Fatalf("Authenticate() error = %v", err)
			}
			if _, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1}); err != nil {
				t.Fatalf("Search() error = %v", err)
			}

			// Assert
			if got := seen.Load(); got != tc.want {
				t.Errorf("upstream User-Agent = %v, want %q", got, tc.want)
			}
		})
	}
}

// TestConfigureRestyRetriesOnlyTransportFailures 把两类失败分开断言：连接断开算
// 传输层失败，会按 retry_attempts 重试；上游 5xx 不算，一次都不重试——把状态码
// 也算进重试条件会让限流与故障变成连续撞上游。
func TestConfigureRestyRetriesOnlyTransportFailures(t *testing.T) {
	tests := []struct {
		name          string
		retryAttempts int
		handler       http.HandlerFunc
		wantRequests  int32
	}{
		{
			name:          "transport failure retries when enabled",
			retryAttempts: 1,
			handler:       closeWithoutResponse,
			wantRequests:  2,
		},
		{
			name:          "transport failure does not retry by default",
			retryAttempts: 0,
			handler:       closeWithoutResponse,
			wantRequests:  1,
		},
		{
			name:          "upstream 5xx is never retried",
			retryAttempts: 1,
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantRequests: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				tc.handler(w, r)
			}))
			defer server.Close()

			client := resty.New()
			ConfigureResty(client, HTTPOptions{RetryAttempts: tc.retryAttempts})

			// Act
			_, _ = client.R().Get(server.URL)

			// Assert
			if got := requests.Load(); got != tc.wantRequests {
				t.Errorf("upstream saw %d requests, want %d", got, tc.wantRequests)
			}
		})
	}
}

// TestConfigureRestyUsesConfiguredRetryBackoff 用真实计时证明 system.retry_wait_ms
// 与 retry_max_wait_ms 真的设到了 resty 上。断言的是每次请求到达服务端的间隔，
// 不是总时长：resty 的退避带抖动（jitterBackoff 在 [min, 2*min) 里取随机值），
// 总时长不可预测，但"第 N 次间隔的下界"是确定的。
//
// resty 的语义值得写在这里，因为下面三条用例的下界都依赖它：
//   - 首次重试间隔恒等于 waitTime——jitterBackoff 有"算出来比 min 小就取 min"的兜底；
//   - 第 N 次间隔的下界是 waitTime*2^(N-1)，前提是 maxWaitTime 没把它压住；
//   - maxWaitTime 压住时，间隔回落到 waitTime。
func TestConfigureRestyUsesConfiguredRetryBackoff(t *testing.T) {
	tests := []struct {
		name string
		opts HTTPOptions
		// wantGaps 是期望的请求间隔下界，长度等于重试次数。
		wantGaps []time.Duration
		// wantUnder 非零时，额外要求总等待小于它，用来把"回落到内置默认值"
		// 和"用了另一条用例里配的那个值"区分开。
		wantUnder time.Duration
	}{
		{
			name:     "configured wait is sent on the wire",
			opts:     HTTPOptions{RetryAttempts: 2, RetryWaitTime: 400 * time.Millisecond, RetryMaxWaitTime: 400 * time.Millisecond},
			wantGaps: []time.Duration{400 * time.Millisecond, 400 * time.Millisecond},
		},
		{
			// 没配就用内置默认 200 毫秒：断言它小于 400 毫秒，是为了和上一条区分开，
			// 证明回落的是默认值而不是碰巧的某个等待。
			name:      "zero falls back to the built-in 200ms",
			opts:      HTTPOptions{RetryAttempts: 1},
			wantGaps:  []time.Duration{200 * time.Millisecond},
			wantUnder: 400 * time.Millisecond,
		},
		{
			// max 放得开时，第二次等待必须比首次翻倍。这一条把 maxWaitTime 与
			// waitTime 区分开：只配 wait 不放 max，第二次间隔仍会被压回 waitTime。
			name:     "max allows the backoff to double",
			opts:     HTTPOptions{RetryAttempts: 3, RetryWaitTime: 100 * time.Millisecond, RetryMaxWaitTime: 800 * time.Millisecond},
			wantGaps: []time.Duration{100 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			var mu sync.Mutex
			var arrivals []time.Time
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				arrivals = append(arrivals, time.Now())
				mu.Unlock()
				closeWithoutResponse(w, r)
			}))
			defer server.Close()

			client := resty.New()
			ConfigureResty(client, tc.opts)

			// Act
			_, _ = client.R().Get(server.URL)

			// Assert
			mu.Lock()
			defer mu.Unlock()
			if len(arrivals) != len(tc.wantGaps)+1 {
				t.Fatalf("upstream saw %d requests, want %d", len(arrivals), len(tc.wantGaps)+1)
			}
			for i, want := range tc.wantGaps {
				gap := arrivals[i+1].Sub(arrivals[i])
				if gap < want {
					t.Errorf("gap before retry %d = %v, want at least %v", i+1, gap, want)
				}
			}
			if tc.wantUnder > 0 {
				total := arrivals[len(arrivals)-1].Sub(arrivals[0])
				if total >= tc.wantUnder {
					t.Errorf("total wait = %v, want it under %v (the configured value in the other case)", total, tc.wantUnder)
				}
			}
		})
	}
}

// closeWithoutResponse 让服务端直接断开连接，制造一次传输层失败。
func closeWithoutResponse(w http.ResponseWriter, _ *http.Request) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return
	}
	_ = conn.(*net.TCPConn).Close()
}

// TestConfiguredTimeoutSurvivesLaterHTTPOptions 钉住两件事，都用"上游拖过超时"
// 这个可观察的结果来证明，而不是只断言接口被调用过：
//
//   - 配置里的 engines.<name>.timeout 真的设到了客户端上（适配器内置 30 秒，
//     20 毫秒必须很快失败，否则这个旋钮是死的）；
//   - 之后为 UA 或重试再下发一次进程级选项，不会把已经设好的超时抹回默认值。
//     装配顺序是先构造适配器（带超时）再由注册表下发 system.*，两条路都会走到。
func TestConfiguredTimeoutSurvivesLaterHTTPOptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
	}))
	defer server.Close()

	adapter := NewFofaAdapterWithBaseURL("test-key", "", server.URL)
	if !ApplyHTTPOptions(adapter, HTTPOptions{Timeout: 20 * time.Millisecond}) {
		t.Fatal("fofa adapter does not implement HTTPOptionsApplier")
	}
	registry := NewEngineRegistry()
	registry.Register("fofa", adapter)
	registry.SetHTTPOptions(HTTPOptions{UserAgent: "unimap-probe/2.0"})

	if err := adapter.Authenticate(context.Background()); err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	start := time.Now()
	_, err := adapter.Search(context.Background(), `ip="127.0.0.1"`, SearchOptions{Page: 1, PageSize: 1})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("Search() should fail when the configured timeout is shorter than the upstream delay")
	}
	if elapsed > 250*time.Millisecond {
		t.Errorf("Search() took %v, want it to give up near the configured 20ms timeout", elapsed)
	}
}

// TestConfigureRestyKeepsBuiltinTimeoutForZeroValue 说明零值的含义：调用方没有
// 指定超时时保留适配器内置的那个，而不是被改成 0（那会让请求永远不超时）。
func TestConfigureRestyKeepsBuiltinTimeoutForZeroValue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":false,"size":0,"results":[]}`))
	}))
	defer server.Close()

	client := resty.New().SetTimeout(40 * time.Millisecond)
	ConfigureResty(client, HTTPOptions{UserAgent: "probe/1.0"})

	start := time.Now()
	_, err := client.R().Get(server.URL)
	if err == nil {
		t.Fatal("request should fail: the built-in timeout is shorter than the upstream delay")
	}
	if elapsed := time.Since(start); elapsed > 120*time.Millisecond {
		t.Errorf("request took %v, want it to give up near the built-in 40ms timeout", elapsed)
	}
}
