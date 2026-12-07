package executor_test

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// verifyStubAdapter 每次调用都造一条新资产指向本地监听端口。它刻意不保存任何
// 可变状态：这个测试会并发调用它，任何计数器都会变成测试自己制造的竞态。
type verifyStubAdapter struct {
	port int
}

func (verifyStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "fofa", Enabled: true, AuthMethod: engine.AuthMethodAPIKey}
}

func (verifyStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "fofa"}
}

func (verifyStubAdapter) Authenticate(context.Context) error { return nil }
func (verifyStubAdapter) IsAuthenticated() bool              { return true }
func (verifyStubAdapter) SetProxy(string)                    {}

func (verifyStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "fofa", HasAPIKey: true, BalanceKnown: true, APIKeyBalance: 100}, nil
}

func (a verifyStubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	return &engine.SearchResult{Assets: []*model.Asset{{IP: "127.0.0.1", Port: a.port}}}, nil
}

// httpBannerListener 对每一次连接回一个 HTTP 响应头，好让验证器真的识别出协议。
// 用真实监听而不是 mock，验证路径才包含拨号与探测本身。
func httpBannerListener(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 1024)
				_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
				_, _ = c.Read(buf)
				_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"))
			}(conn)
		}
	}()

	return ln.Addr().(*net.TCPAddr).Port
}

func verifiedExecutor(t *testing.T, port int) *executor.Executor {
	t.Helper()
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", verifyStubAdapter{port: port})
	e := executor.NewExecutor(registry, processor.NewResultProcessor())
	e.Verifier().AllowPrivateIP = true
	return e
}

func runVerifyingQuery(e *executor.Executor) (*executor.ExecuteResponse, error) {
	return e.Execute(context.Background(), &executor.ExecuteRequest{
		Queries:     []executor.EngineQuery{{Engine: "fofa", Query: "ip=127.0.0.1"}},
		Mode:        executor.ModePassive,
		VerifyAlive: true,
		MaxAssets:   5,
	})
}

// 并发查询各自触发端口验证。执行器过去会在共享的 verifier 上写一个 Mode 字段，
// 并发路径因此是 write/write 竞态（该字段无人读取，所以行为了无变化，-race 却会
// 报错）。这个用例保证并发查询走验证路径时不再有竞态，同时守住"验证没有被悄悄
// 关掉"：断言的 open/http 只有真的拨号并探测过才可能出现。
func TestConcurrentQueriesVerifyWithoutRacing(t *testing.T) {
	port := httpBannerListener(t)
	e := verifiedExecutor(t, port)

	// 先单跑一次：证明这条路径确实做了验证，而不是把验证跳过当成"没有竞态"。
	resp, err := runVerifyingQuery(e)
	require.NoError(t, err)
	require.Len(t, resp.Assets, 1)
	require.NotNil(t, resp.Assets[0].Verification, "the asset must carry verification evidence")
	require.Equal(t, "open", resp.Assets[0].Verification.Status)
	require.Equal(t, "http", resp.Assets[0].Verification.Service)

	const workers, rounds = 8, 5
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := make([]string, 0)

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				resp, err := runVerifyingQuery(e)
				var problem string
				switch {
				case err != nil:
					problem = fmt.Sprintf("query failed: %v", err)
				case len(resp.Assets) != 1:
					problem = fmt.Sprintf("expected 1 asset, got %d", len(resp.Assets))
				case resp.Assets[0].Verification == nil:
					problem = "asset has no verification evidence"
				case resp.Assets[0].Verification.Status != "open":
					problem = fmt.Sprintf("status = %q", resp.Assets[0].Verification.Status)
				}
				if problem != "" {
					mu.Lock()
					failures = append(failures, problem)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	assert.Empty(t, failures, "concurrent verified queries must all succeed")
}
