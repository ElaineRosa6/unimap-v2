package engine_test

import (
	"context"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 聚合查询里查不到配额的引擎不能凭空消失：调用方会把"没数据"读成"没问题"。
// 它必须留在结果里，并带上 balance_known=false 与原因。
func TestGetQuotaStatusKeepsEngineWhoseLookupFailed(t *testing.T) {
	registry := engine.NewEngineRegistry()
	// 指向必然拒绝连接的地址：Authenticate 是本地判断，GetQuota 会失败。
	adapter := engine.NewFofaAdapterWithBaseURL("key", "", "http://127.0.0.1:1")
	require.NoError(t, adapter.Authenticate(context.Background()))
	registry.Register("fofa", adapter)

	status := registry.GetQuotaStatus(context.Background())

	quota, ok := status["fofa"]
	require.True(t, ok, "查询失败的引擎仍要出现在聚合结果里")
	assert.False(t, quota.BalanceKnown)
	assert.NotEmpty(t, quota.Error, "要说清楚为什么这次余额未知")
	assert.Zero(t, quota.APIKeyBalance)
}
