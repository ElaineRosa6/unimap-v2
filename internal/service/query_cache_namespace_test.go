package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

func executeForCacheTest(t *testing.T, svc *service.V2QueryService, req service.QueryRequest) {
	t.Helper()
	req.Queries = map[string]string{"mock": "app=nginx"}
	req.Mode = executor.ModePassive
	_, err := svc.Execute(context.Background(), req)
	require.NoError(t, err)
}

// 分页与预算都进缓存键：第 2 页、另一个页宽、另一个总量预算都不是重复请求。
func TestQueryCacheSeparatesPagesWidthsAndBudgets(t *testing.T) {
	registry := engine.NewEngineRegistry()
	mock := newMockAdapter("mock", []*model.Asset{{IP: "10.0.0.1", Port: 80, Source: "mock"}})
	registry.Register("mock", mock)
	svc := service.NewV2QueryService(registry)

	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 10, Page: 1})
	assert.Equal(t, 1, mock.calls())
	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 10, Page: 1})
	assert.Equal(t, 1, mock.calls(), "an identical request is still a cache hit")

	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 10, Page: 2})
	assert.Equal(t, 2, mock.calls(), "page 2 must not be served page 1's cached result")
	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 20, Page: 1})
	assert.Equal(t, 3, mock.calls(), "a different upstream width is a different request")
	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 10, Page: 1, MaxAssets: 5})
	assert.Equal(t, 4, mock.calls(), "a different result budget is a different request")
}

// 换凭据就是换适配器，也就是换数据权限范围：旧凭据下取到的结果不能继续命中
// 缓存，否则新账号会看到上一个账号的查询结果。
func TestQueryCacheIsDroppedWhenCredentialsAreReplaced(t *testing.T) {
	registry := engine.NewEngineRegistry()
	oldAdapter := newMockAdapter("mock", []*model.Asset{{IP: "10.0.0.1", Port: 80, Source: "mock"}})
	registry.Register("mock", oldAdapter)
	svc := service.NewV2QueryService(registry)

	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 10})
	assert.Equal(t, 1, oldAdapter.calls())

	// 新凭据热替换：同名引擎重新注册。
	newAdapter := newMockAdapter("mock", []*model.Asset{{IP: "10.0.0.2", Port: 443, Source: "mock"}})
	registry.Register("mock", newAdapter)

	executeForCacheTest(t, svc, service.QueryRequest{PageSize: 10})
	assert.Equal(t, 1, oldAdapter.calls(), "the previous credential set must not answer again")
	assert.Equal(t, 1, newAdapter.calls(), "the new credential set must run its own query")
}
