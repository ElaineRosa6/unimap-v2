package executor_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
)

// poolQuotaStub 是"余额已知的池成员"：余额为 0 时搜索会被上游拒绝（402），余额为
// 正时返回一条资产。用它验证执行器不会拿第一把 Key 的余额短路整个请求。
type poolQuotaStub struct {
	id       string
	balance  float64
	known    bool
	assets   []*model.Asset
	searches int
}

func (a *poolQuotaStub) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "fofa", Enabled: true, AuthMethod: engine.AuthMethodAPIKey}
}

func (a *poolQuotaStub) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "fofa"}
}

func (a *poolQuotaStub) Authenticate(context.Context) error { return nil }

func (a *poolQuotaStub) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	a.searches++
	if a.balance <= 0 {
		return nil, engine.SearchFailure("fofa", 402, "quota exceeded", nil)
	}
	return &engine.SearchResult{Assets: a.assets}, nil
}

func (a *poolQuotaStub) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "fofa", HasAPIKey: true, BalanceKnown: a.known, APIKeyBalance: a.balance}, nil
}

func (a *poolQuotaStub) IsAuthenticated() bool { return true }
func (a *poolQuotaStub) SetProxy(string)       {}

func pooledExecutor(t *testing.T, members ...pool.Member) *executor.Executor {
	t.Helper()
	pooled, err := pool.New("fofa", members, pool.Options{})
	require.NoError(t, err)
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", pooled)
	return executor.NewExecutor(registry, processor.NewResultProcessor())
}

func runPooledFofaQuery(t *testing.T, e *executor.Executor) *executor.ExecuteResponse {
	t.Helper()
	resp, err := e.Execute(context.Background(), &executor.ExecuteRequest{
		Queries:   []executor.EngineQuery{{Engine: "fofa", Query: "ip=203.0.113.5"}},
		Mode:      executor.ModePassive,
		MaxAssets: 10,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	return resp
}

// 池子里第一把 Key 余额为 0、第二把还有余额：请求必须照常发出去，由池子换成第二把，
// 而不是被第一把 Key 的余额短路成"额度耗尽"。
func TestExecutorDoesNotShortCircuitOnFirstCredentialBalance(t *testing.T) {
	empty := &poolQuotaStub{id: "empty", balance: 0, known: true}
	funded := &poolQuotaStub{
		id: "funded", balance: 100, known: true,
		assets: []*model.Asset{{IP: "203.0.113.5", Port: 443, Protocol: "https", Source: "fofa", Sources: []string{"fofa"}}},
	}
	e := pooledExecutor(t,
		pool.Member{ID: "empty", Adapter: empty},
		pool.Member{ID: "funded", Adapter: funded},
	)

	resp := runPooledFofaQuery(t, e)

	assert.Empty(t, resp.Errors, "第二把 Key 有余额时不该报额度耗尽")
	assert.Equal(t, 1, empty.searches, "余额为 0 的成员会被尝试一次并被上游拒绝")
	assert.Equal(t, 1, funded.searches)
	require.Contains(t, resp.EngineStats, "fofa")
	assert.Equal(t, 1, resp.EngineStats["fofa"].TotalAssets)
	assert.Equal(t, "funded", resp.EngineStats["fofa"].CredentialID, "结果与消耗要归到真正出结果的那把 Key")
}

// 反向对照：全池余额都确认是 0 时，仍然要在发出搜索请求之前短路——这正是 F4 保留的
// 行为：确认耗尽不等于未知。
func TestExecutorStillShortCircuitsWhenEveryCredentialIsConfirmedEmpty(t *testing.T) {
	empty := &poolQuotaStub{id: "empty", balance: 0, known: true}
	e := pooledExecutor(t, pool.Member{ID: "empty", Adapter: empty})

	resp := runPooledFofaQuery(t, e)

	require.NotEmpty(t, resp.Errors)
	assert.Contains(t, resp.Errors[0], "quota exhausted")
	assert.Equal(t, 0, empty.searches, "确认耗尽时不该再花一次搜索请求")
}

// 池子里的余额只要有一个成员没确认，整个池子就是未知：既不能短路，也不能当成耗尽。
func TestExecutorDoesNotShortCircuitWhenAnyPoolBalanceIsUnknown(t *testing.T) {
	unknown := &poolQuotaStub{id: "unknown", balance: 0, known: false}
	funded := &poolQuotaStub{id: "funded", balance: 5, known: true, assets: []*model.Asset{{IP: "203.0.113.5", Port: 443}}}
	e := pooledExecutor(t,
		pool.Member{ID: "unknown", Adapter: unknown},
		pool.Member{ID: "funded", Adapter: funded},
	)

	resp := runPooledFofaQuery(t, e)

	assert.Empty(t, resp.Errors, "余额未知不是额度耗尽")
	assert.Equal(t, 1, unknown.searches)
	assert.Len(t, resp.Assets, 1)
}
