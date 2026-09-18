package icp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// blockUntilClientGivesUp 挂住请求，直到客户端超时或取消连接。
func blockUntilClientGivesUp() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
}

// 上游变慢只影响它自己那一个类型：Search 仍然成功返回，失败原因写在分组的
// error 里，而不会把整次调用变成错误。
func TestSearchReportsSlowUpstreamAsPerTypeError(t *testing.T) {
	slow := blockUntilClientGivesUp()
	defer slow.Close()

	client := NewClient(Config{Enabled: true, BaseURL: slow.URL, Timeout: 1})

	start := time.Now()
	result, err := client.Search(context.Background(), "qq.com", []string{"web"}, 1, 5)
	elapsed := time.Since(start)

	require.NoError(t, err, "慢上游是分组失败，不是整次调用失败")
	require.Len(t, result.Groups, 1)
	assert.Contains(t, result.Groups[0].Error, "deadline exceeded")
	assert.Empty(t, result.Groups[0].Results)
	assert.Zero(t, result.Groups[0].Total)
	assert.Less(t, elapsed, 5*time.Second, "客户端超时必须真的生效")
}

// 调用方取消时不必等满超时：请求要立刻结束，并把取消原因如实写进分组。
func TestSearchStopsOnContextCancellation(t *testing.T) {
	blocked := blockUntilClientGivesUp()
	defer blocked.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := NewClient(Config{Enabled: true, BaseURL: blocked.URL, Timeout: 30})
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	result, err := client.Search(ctx, "qq.com", []string{"web"}, 1, 5)
	elapsed := time.Since(start)

	require.NoError(t, err)
	require.Len(t, result.Groups, 1)
	assert.Contains(t, result.Groups[0].Error, "context canceled")
	assert.Less(t, elapsed, 5*time.Second, "取消后不应继续等待 30 秒超时")
}
