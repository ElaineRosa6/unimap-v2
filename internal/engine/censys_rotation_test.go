// Censys 的池子行为要在一段真实 HTTP 上验证，所以用例放在外部测试包：适配器在
// internal/engine 里，池子在 internal/engine/pool 里，只有外部包能同时 import
// 两者（engine 不能反向依赖 pool）。
package engine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
)

// 上游只认第二把 Key，用第一把打回来 401：池子要换到第二把，并把结果的归属记在
// 真正出结果的那把上；被拒绝的那把进入冷却。
func TestCensysPoolRotationMatrix(t *testing.T) {
	engine.ResetCensysTierMemory()

	const (
		rejectedToken = "censys_rejected_pat"
		workingToken  = "censys_working_pat"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+workingToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"Authorization token is invalid"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"hits":[{"ip":"203.0.113.10","services":[{"port":443,"protocol":"HTTPS"}]}],"total":1}}`))
	}))
	defer server.Close()

	rejected := engine.NewCensysAdapterWithBaseURL(rejectedToken, server.URL)
	rejected.SetCredentialID("censys#first")
	working := engine.NewCensysAdapterWithBaseURL(workingToken, server.URL)
	working.SetCredentialID("censys#second")

	pooled, err := pool.New("censys", []pool.Member{
		{ID: "censys#first", Adapter: rejected},
		{ID: "censys#second", Adapter: working},
	}, pool.Options{})
	require.NoError(t, err)

	result, err := pooled.Search(context.Background(), "host.ip = 203.0.113.10", engine.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	assert.Equal(t, "censys#second", result.CredentialID, "结果要归到真正出结果的那把 Key")
	assert.False(t, pooled.Memory().Usable("censys", "censys#first", "", time.Now()), "被拒绝的 Key 进入冷却")
	// 两把都还没被上游按档位拒绝过，所以档位结论仍是"没探测过"。
	assert.True(t, rejected.Probe().SearchAvailable)
	assert.True(t, working.Probe().SearchAvailable)
}

// 档位限制不是这把 Key 的错：搜索被 403 拒绝时池子不换 Key（换同档位的 Key 一样
// 不能搜，白试只是多花一次请求），也不把这把 Key 记成失效。
func TestCensysTierRestrictionDoesNotRotate(t *testing.T) {
	engine.ResetCensysTierMemory()

	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"detail":"This endpoint requires an organization ID for API access.","status":403,"title":"Forbidden"}`))
	}))
	defer server.Close()

	members := make([]pool.Member, 0, 2)
	for _, id := range []string{"censys#first", "censys#second"} {
		adapter := engine.NewCensysAdapterWithBaseURL("censys_free_pat", server.URL)
		adapter.SetCredentialID(id)
		members = append(members, pool.Member{ID: id, Adapter: adapter})
	}
	pooled, err := pool.New("censys", members, pool.Options{})
	require.NoError(t, err)

	_, err = pooled.Search(context.Background(), "host.ip = 8.8.8.8", engine.SearchOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires an organization ID", "要把上游原话带给使用者")
	failed := engine.ClassifyCredentialFailure("censys", err)
	require.NotNil(t, failed)
	assert.Equal(t, engine.FailureForbidden, failed.Kind, "档位限制是权限问题，不是这把 Key 无效")
	assert.False(t, failed.AnotherMemberMayHelp(), "换同档位的 Key 也一样不能搜")
	assert.Equal(t, 1, attempts, "档位限制只该试一把 Key，不是把池子试穿")
	assert.True(t, pooled.Memory().Usable("censys", "censys#first", "", time.Now()), "档位限制不该冷却凭据")
}
