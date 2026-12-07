package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

// runCachedQuery 用不同的上游语法打同一个 mock 引擎，让每个请求落到不同的缓存键上。
func runCachedQuery(t *testing.T, svc *service.V2QueryService, query string) {
	t.Helper()
	_, err := svc.Execute(context.Background(), service.QueryRequest{
		Queries: map[string]string{"mock": query},
		Mode:    executor.ModePassive,
	})
	require.NoError(t, err)
}

func cacheTestService(t *testing.T) (*service.V2QueryService, *mockAdapter) {
	t.Helper()
	registry := engine.NewEngineRegistry()
	mock := newMockAdapter("mock", []*model.Asset{{IP: "10.0.0.1", Port: 80, Source: "mock"}})
	registry.Register("mock", mock)
	return service.NewV2QueryService(registry), mock
}

// TestQueryCacheCapacityComesFromConfiguration：容量上限是 system.query_cache.max_entries
// 给的那个值，不是写死的 200。配 2 时第三条入库就把整表冲掉，所以第一条再问一次
// 必须重新打上游。
func TestQueryCacheCapacityComesFromConfiguration(t *testing.T) {
	svc, mock := cacheTestService(t)
	svc.SetCacheMaxEntries(2)

	for _, query := range []string{"app=nginx", "app=redis", "app=mysql"} {
		runCachedQuery(t, svc, query)
	}
	assert.Equal(t, 3, mock.calls())

	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 4, mock.calls(), "容量只有 2，第一条早被第三条冲掉了，不能命中")
}

// TestQueryCacheKeepsDefaultCapacity 是对照：不设容量时用内置默认值，所以三条以内的
// 重复请求都命中缓存——这条守不住，"容量可配"就可能是靠把缓存整个关掉实现的。
func TestQueryCacheKeepsDefaultCapacity(t *testing.T) {
	svc, mock := cacheTestService(t)

	for _, query := range []string{"app=nginx", "app=redis", "app=mysql"} {
		runCachedQuery(t, svc, query)
	}
	assert.Equal(t, 3, mock.calls())

	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 3, mock.calls(), "默认容量远大于 3 条，重复请求必须命中")
}

// TestQueryCacheTTLComesFromConfiguration：TTL 是 system.query_cache.ttl_seconds 给的
// 值。配成 50 毫秒，过期之后再问同一件事必须重新打上游。
func TestQueryCacheTTLComesFromConfiguration(t *testing.T) {
	svc, mock := cacheTestService(t)
	svc.SetCacheTTL(50 * time.Millisecond)

	runCachedQuery(t, svc, "app=nginx")
	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 1, mock.calls(), "还没过期，第二次必须命中")

	time.Sleep(80 * time.Millisecond)
	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 2, mock.calls(), "过了配置的 TTL，必须重新问上游")
}

// TestSetCacheTTLZeroKeepsDefault：0 与负值表示"用内置默认值"，不是"立即过期"。
// 少这一条归一，配置里漏写 ttl_seconds 就会让缓存永远不命中。
func TestSetCacheTTLZeroKeepsDefault(t *testing.T) {
	svc, mock := cacheTestService(t)

	svc.SetCacheTTL(0)
	runCachedQuery(t, svc, "app=nginx")
	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 1, mock.calls(), "0 表示默认 TTL，缓存照常用")

	svc.SetCacheTTL(-time.Second)
	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 1, mock.calls(), "负值同样归一到默认 TTL")
}

// TestSetCacheMaxEntriesZeroKeepsDefault：容量传 0 或负值归一到内置默认值，而不是
// "一条都存不下"。
func TestSetCacheMaxEntriesZeroKeepsDefault(t *testing.T) {
	svc, mock := cacheTestService(t)

	svc.SetCacheMaxEntries(0)
	for _, query := range []string{"app=nginx", "app=redis"} {
		runCachedQuery(t, svc, query)
	}
	runCachedQuery(t, svc, "app=nginx")
	assert.Equal(t, 2, mock.calls(), "0 表示默认容量，前两条都还在缓存里")
}
