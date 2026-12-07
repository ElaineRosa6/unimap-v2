package pool

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callLog 记录每个成员被调用了多少次，顺序就是池子的选择顺序。
type callLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *callLog) add(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, id)
}

func (l *callLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.entries...)
}

// stubAdapter 是一个可按剧本失败的引擎适配器。它只回答"这次调用成功还是怎么
// 失败"，让测试关心池子的选择逻辑，而不是 HTTP。
type stubAdapter struct {
	id       string
	log      *callLog
	failure  *engine.CredentialError
	result   *engine.SearchResult
	quota    *engine.QuotaStatus
	quotaErr error
	authErr  *engine.CredentialError
}

func (s *stubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "fofa", Enabled: true, AuthMethod: engine.AuthMethodAPIKey}
}

func (s *stubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "fofa"}
}

func (s *stubAdapter) Authenticate(context.Context) error {
	if s.authErr != nil {
		return s.authErr
	}
	return nil
}

func (s *stubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	if s.log != nil {
		s.log.add(s.id)
	}
	if s.failure != nil {
		return nil, s.failure
	}
	return s.cloneResult(), nil
}

// cloneResult 每次调用都交出一个新的结果对象：真实适配器在 Search 里构造结果，
// 池子会在这个对象上写 CredentialID，多个并发请求共用一份会被 -race 逮住。
func (s *stubAdapter) cloneResult() *engine.SearchResult {
	if s.result == nil {
		return nil
	}
	cloned := *s.result
	return &cloned
}

func (s *stubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	if s.quotaErr != nil {
		return nil, s.quotaErr
	}
	if s.quota == nil {
		return &engine.QuotaStatus{Engine: "fofa"}, nil
	}
	return s.quota, nil
}

func (s *stubAdapter) IsAuthenticated() bool { return true }
func (s *stubAdapter) SetProxy(string)       {}

func member(id string, adapter engine.EngineAdapter) Member {
	return Member{ID: id, Adapter: adapter}
}

func successResult() *engine.SearchResult {
	return &engine.SearchResult{Assets: nil}
}

func TestPoolTriesMembersInConfiguredOrderUntilOneSucceeds(t *testing.T) {
	log := &callLog{}
	members := []Member{
		member("fofa#legacy", &stubAdapter{id: "fofa#legacy", log: log, failure: engine.SearchFailure("fofa", 401, "invalid key", nil)}),
		member("fofa#0", &stubAdapter{id: "fofa#0", log: log, failure: engine.SearchFailure("fofa", 429, "too many requests", nil)}),
		member("fofa#1", &stubAdapter{id: "fofa#1", log: log, result: successResult()}),
	}
	pooled, err := New("fofa", members, Options{})
	require.NoError(t, err)

	result, err := pooled.Search(context.Background(), "title=login", engine.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"fofa#legacy", "fofa#0", "fofa#1"}, log.list(), "按配置顺序换 Key")
	assert.Equal(t, "fofa#1", result.CredentialID, "结果与消耗要归到真正出结果的那把 Key")

	// 下次从最近可用的那把开始，不再先撞一遍已知失效的 Key。
	result, err = pooled.Search(context.Background(), "title=login", engine.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, "fofa#1", result.CredentialID)
	assert.Equal(t, []string{"fofa#legacy", "fofa#0", "fofa#1", "fofa#1"}, log.list())
}

func TestPoolBadKeyFallsThroughToGoodKey(t *testing.T) {
	log := &callLog{}
	bad := &stubAdapter{id: "bad", log: log, failure: engine.SearchFailure("fofa", 401, "invalid key", nil)}
	good := &stubAdapter{id: "good", log: log, result: successResult()}
	pooled, err := New("fofa", []Member{member("bad", bad), member("good", good)}, Options{})
	require.NoError(t, err)

	result, err := pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, "good", result.CredentialID)
	assert.Equal(t, []string{"bad", "good"}, log.list())
	assert.False(t, pooled.Memory().Usable("fofa", "bad", "", time.Now()), "被拒绝的 Key 要进入冷却")
}

// 403 是权限问题，不是这把 Key 的问题：换 Key 没有意义，池子不许重试。
func TestPoolForbiddenDoesNotRotate(t *testing.T) {
	log := &callLog{}
	forbidden := &stubAdapter{id: "forbidden", log: log, failure: engine.SearchFailure("fofa", 403, "permission denied", nil)}
	next := &stubAdapter{id: "next", log: log, result: successResult()}
	pooled, err := New("fofa", []Member{member("forbidden", forbidden), member("next", next)}, Options{})
	require.NoError(t, err)

	_, err = pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.Error(t, err)
	assert.Equal(t, []string{"forbidden"}, log.list(), "权限问题不换 Key")
	var classified *engine.CredentialError
	require.True(t, errors.As(err, &classified))
	assert.Equal(t, engine.FailureForbidden, classified.Kind)
	assert.Equal(t, "forbidden", classified.CredentialID)
	assert.True(t, pooled.Memory().Usable("fofa", "forbidden", "", time.Now()), "权限失败不是这把 Key 的过错，不该冷却它")
}

// 5xx 是上游的问题，换 Key 只是把同一个故障再撞一遍。
func TestPoolUpstreamFailureDoesNotRotate(t *testing.T) {
	log := &callLog{}
	failing := &stubAdapter{id: "a", log: log, failure: engine.SearchFailure("fofa", 503, "service unavailable", nil)}
	next := &stubAdapter{id: "b", log: log, result: successResult()}
	pooled, err := New("fofa", []Member{member("a", failing), member("b", next)}, Options{})
	require.NoError(t, err)

	_, err = pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.Error(t, err)
	assert.Equal(t, []string{"a"}, log.list())
	var classified *engine.CredentialError
	require.True(t, errors.As(err, &classified))
	assert.Equal(t, engine.FailureUpstream, classified.Kind)
}

// 一次逻辑操作只有一份尝试预算：4 个成员、预算 2，就只能试 2 个。
func TestPoolAttemptBudgetBoundsRotation(t *testing.T) {
	log := &callLog{}
	members := make([]Member, 0, 4)
	for _, id := range []string{"a", "b", "c", "d"} {
		members = append(members, member(id, &stubAdapter{id: id, log: log, failure: engine.SearchFailure("fofa", 429, "too many requests", nil)}))
	}
	pooled, err := New("fofa", members, Options{MaxAttempts: 2})
	require.NoError(t, err)

	_, err = pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.Error(t, err)
	assert.Equal(t, []string{"a", "b"}, log.list())
	assert.Contains(t, err.Error(), "2 of 4 credentials tried")
}

// 同组织的两把 Key 共用一份额度：一把被限流，另一把不会去把同一笔账再花一遍。
func TestPoolSharedQuotaGroupIsNotRetried(t *testing.T) {
	log := &callLog{}
	shared := &stubAdapter{id: "shared-1", log: log, failure: engine.SearchFailure("fofa", 429, "too many requests", nil)}
	sibling := &stubAdapter{id: "shared-2", log: log, result: successResult()}
	independent := &stubAdapter{id: "independent", log: log, result: successResult()}
	pooled, err := New("fofa", []Member{
		{ID: "shared-1", Adapter: shared, QuotaGroup: "org-a"},
		{ID: "shared-2", Adapter: sibling, QuotaGroup: "org-a"},
		{ID: "independent", Adapter: independent, QuotaGroup: "org-b"},
	}, Options{MaxAttempts: 3})
	require.NoError(t, err)

	result, err := pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"shared-1", "independent"}, log.list(), "同组兄弟被跳过，别的组照常尝试")
	assert.Equal(t, "independent", result.CredentialID)
}

// 范围未知（没有 quota_group）时不能假设成员互不影响，但也不能无限试：预算兜住。
func TestPoolUnknownQuotaScopeIsBoundedByAttemptBudget(t *testing.T) {
	log := &callLog{}
	members := make([]Member, 0, 3)
	for _, id := range []string{"a", "b", "c"} {
		members = append(members, member(id, &stubAdapter{id: id, log: log, failure: engine.SearchFailure("fofa", 429, "too many requests", nil)}))
	}
	pooled, err := New("fofa", members, Options{MaxAttempts: 3})
	require.NoError(t, err)

	_, err = pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.Error(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, log.list())
}

// 余额未知不等于额度耗尽：只有全部可用成员的余额都确认已知时，池子才报已知。
func TestPoolQuotaAggregationKeepsUnknownUnknown(t *testing.T) {
	known := func(balance float64) *stubAdapter {
		return &stubAdapter{id: "known", quota: &engine.QuotaStatus{Engine: "fofa", HasAPIKey: true, BalanceKnown: true, APIKeyBalance: balance}}
	}
	unknown := &stubAdapter{id: "unknown", quotaErr: errors.New("quota endpoint returned 503")}

	pooled, err := New("fofa", []Member{member("known", known(0)), member("unknown", unknown)}, Options{})
	require.NoError(t, err)
	quota, err := pooled.GetQuota(context.Background())
	require.NoError(t, err)
	assert.False(t, quota.BalanceKnown, "有一个成员的余额查不到，整个池子的余额就是未知")
	assert.Contains(t, quota.Error, "quota endpoint returned 503")

	pooled, err = New("fofa", []Member{member("a", known(0)), member("b", known(7))}, Options{})
	require.NoError(t, err)
	quota, err = pooled.GetQuota(context.Background())
	require.NoError(t, err)
	assert.True(t, quota.BalanceKnown)
	assert.Equal(t, float64(7), quota.APIKeyBalance, "池子余额是各成员之和，不是第一把 Key 的余额")

	pooled, err = New("fofa", []Member{member("a", known(0)), member("b", known(0))}, Options{})
	require.NoError(t, err)
	quota, err = pooled.GetQuota(context.Background())
	require.NoError(t, err)
	assert.True(t, quota.BalanceKnown)
	assert.Equal(t, float64(0), quota.APIKeyBalance, "只有确认全池为 0 才允许上层短路")
}

// 装不满一个池子时不许假装还能用：全部冷却/失效要如实报"没有可用凭据"。
func TestPoolReportsNoUsableCredentialWhenEverythingIsCooling(t *testing.T) {
	pooled, err := New("fofa", []Member{member("only", &stubAdapter{id: "only", result: successResult()})}, Options{})
	require.NoError(t, err)
	pooled.Memory().MarkFailure("fofa", "only", "", engine.SearchFailure("fofa", 401, "invalid key", nil), time.Now())

	_, err = pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNoUsableCredential), "错误要能被识别成\"没有可用凭据\"，实际是 %v", err)
}

func TestPoolAuthenticateRotatesMembers(t *testing.T) {
	bad := &stubAdapter{id: "bad", authErr: engine.SearchFailure("fofa", 401, "invalid key", nil)}
	good := &stubAdapter{id: "good"}
	pooled, err := New("fofa", []Member{member("bad", bad), member("good", good)}, Options{})
	require.NoError(t, err)

	require.NoError(t, pooled.Authenticate(context.Background()))
	assert.Equal(t, "good", pooled.Memory().Preferred("fofa"))
}

func TestPoolSetProxyReachesEveryMember(t *testing.T) {
	first := &proxyRecorder{}
	second := &proxyRecorder{}
	pooled, err := New("fofa", []Member{member("a", first), member("b", second)}, Options{})
	require.NoError(t, err)
	pooled.SetProxy("http://proxy.example.test:8080")
	assert.Equal(t, "http://proxy.example.test:8080", first.proxy)
	assert.Equal(t, "http://proxy.example.test:8080", second.proxy)
}

type proxyRecorder struct {
	stubAdapter
	proxy string
}

func (p *proxyRecorder) SetProxy(proxyURL string) { p.proxy = proxyURL }

// TestPoolSetHTTPOptionsReachesEveryMember 钉住"池子会把 HTTP 选项转发给成员"。
// 池子对外就是一台引擎，装配方只认识注册表；这一层不转发，配了 system.user_agent
// 在池子化的引擎上就静默不生效。
func TestPoolSetHTTPOptionsReachesEveryMember(t *testing.T) {
	first := &httpOptionsRecorder{}
	second := &httpOptionsRecorder{}
	pooled, err := New("fofa", []Member{member("a", first), member("b", second)}, Options{})
	require.NoError(t, err)

	opts := engine.HTTPOptions{UserAgent: "unimap-test/1.0", RetryAttempts: 3}
	pooled.SetHTTPOptions(opts)

	assert.Equal(t, opts, first.options)
	assert.Equal(t, opts, second.options)
}

type httpOptionsRecorder struct {
	stubAdapter
	options engine.HTTPOptions
}

func (r *httpOptionsRecorder) SetHTTPOptions(opts engine.HTTPOptions) { r.options = opts }

func TestPoolRejectsDuplicateOrEmptyMembers(t *testing.T) {
	if _, err := New("fofa", nil, Options{}); err == nil {
		t.Fatal("空池必须报错")
	}
	if _, err := New("", []Member{member("a", &stubAdapter{})}, Options{}); err == nil {
		t.Fatal("缺少引擎名必须报错")
	}
	if _, err := New("fofa", []Member{member("a", &stubAdapter{}), member("a", &stubAdapter{})}, Options{}); err == nil {
		t.Fatal("重复的凭据 id 必须报错")
	}
	if _, err := New("fofa", []Member{{ID: "  "}}, Options{}); err == nil {
		t.Fatal("没有 id 的成员必须报错")
	}
	if _, err := New("fofa", []Member{{ID: "a"}}, Options{}); err == nil {
		t.Fatal("没有适配器的成员必须报错")
	}
}

func TestPoolMetaAndAuthFollowUsableMembers(t *testing.T) {
	pooled, err := New("fofa", []Member{member("a", &stubAdapter{id: "a", result: successResult()})}, Options{})
	require.NoError(t, err)
	assert.Equal(t, "fofa", pooled.Meta().Name)
	assert.True(t, pooled.IsAuthenticated())
	assert.Equal(t, []string{"a"}, pooled.IDs())
}

// 记忆是跨池版本共享的：热更新换的是池对象，不是"哪把 Key 坏了"这件事。
func TestMemoryCooldownExpiresAndPreferenceSurvives(t *testing.T) {
	memory := NewMemory(MemoryOptions{InvalidCooldown: time.Minute})
	pooled, err := New("fofa", []Member{member("a", &stubAdapter{}), member("b", &stubAdapter{})}, Options{Memory: memory})
	require.NoError(t, err)

	now := time.Now()
	memory.MarkFailure("fofa", "a", "", engine.SearchFailure("fofa", 401, "invalid key", nil), now)
	assert.False(t, memory.Usable("fofa", "a", "", now))
	assert.True(t, memory.Usable("fofa", "a", "", now.Add(2*time.Minute)), "冷却到期后要重新给机会")

	memory.MarkSuccess("fofa", "b", now)
	assert.Equal(t, "b", memory.Preferred("fofa"))

	state := memory.State("fofa", "b", "", now)
	assert.False(t, state.Blocked)

	rebuilt, err := New("fofa", []Member{member("a", &stubAdapter{}), member("b", &stubAdapter{})}, Options{Memory: memory})
	require.NoError(t, err)
	assert.Equal(t, "b", rebuilt.Memory().Preferred("fofa"), "新池沿用旧记忆")
	assert.Same(t, memory, pooled.Memory())
}

// 热更新与并发访问：请求各自持有自己拿到的那一版池，替换池对象不会让正在跑的
// 请求读到半新半旧的成员表（-race 下同时验证没有数据竞争）。
func TestPoolHotUpdateUnderConcurrentQueries(t *testing.T) {
	registry := engine.NewEngineRegistry()
	memory := NewMemory(MemoryOptions{})
	newPool := func(id string) *Pool {
		members := []Member{member(id, &stubAdapter{id: id, result: successResult()})}
		pooled, err := New("fofa", members, Options{Memory: memory})
		require.NoError(t, err)
		return pooled
	}
	registry.Register("fofa", newPool("v1"))

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				adapter, err := registry.GetAdapter("fofa")
				if err != nil {
					continue
				}
				result, err := adapter.Search(context.Background(), "q", engine.SearchOptions{})
				if err != nil {
					t.Errorf("并发查询失败: %v", err)
					return
				}
				if result == nil || !strings.HasPrefix(result.CredentialID, "v") {
					t.Errorf("结果没有归属到任何凭据: %+v", result)
					return
				}
			}
		}()
	}
	for version := 0; version < 50; version++ {
		registry.Register("fofa", newPool("v2"))
	}
	close(stop)
	wg.Wait()
}

// slotAwareAdapter 记录池子告诉它的槽位 id：按槽位记忆上游结论的适配器
// （Censys 的档位探测就是按凭据记的）靠这个钩子区分自己属于哪把凭据。
type slotAwareAdapter struct {
	stubAdapter
	credentialID string
}

func (s *slotAwareAdapter) SetCredentialID(id string) { s.credentialID = id }

func TestPoolTellsEachMemberItsCredentialID(t *testing.T) {
	first := &slotAwareAdapter{}
	second := &slotAwareAdapter{}
	_, err := New("censys", []Member{
		{ID: "censys#a", Adapter: first},
		{ID: "censys#b", Adapter: second},
	}, Options{})
	require.NoError(t, err)

	assert.Equal(t, "censys#a", first.credentialID)
	assert.Equal(t, "censys#b", second.credentialID)
}

// TestPoolQPSSpacesOutUpstreamRequests 证明限速真的拦在池子这一层：stub 适配器
// 瞬间返回，所以第二次查询之所以慢，只可能是池子不放过它。用一个很短的 context
// 截止来断言，而不是比墙钟时长——50 毫秒内必须放弃，否则就是没限速。
//
// 同时钉住"等待期间被取消不算一次失败"：上游一次都没被多调用，也不该给这把凭据
// 记一笔。
func TestPoolQPSSpacesOutUpstreamRequests(t *testing.T) {
	log := &callLog{}
	stub := &stubAdapter{id: "a", log: log, result: &engine.SearchResult{}}
	pooled, err := New("fofa", []Member{member("a", stub)}, Options{QPS: 1})
	require.NoError(t, err)

	// 第一次立即放行：桶里那一份初始配额就是给第一个请求准备的。
	_, err = pooled.Search(context.Background(), "q", engine.SearchOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, log.list())

	// 第二次要等 1 秒才轮到，50 毫秒的截止内必须放弃。
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = pooled.Search(ctx, "q", engine.SearchOptions{})
	require.Error(t, err)
	// 错误要说得清"卡在限速上"：rate 包的原话是 would exceed context deadline，
	// 不包一层的话读起来像这次查询自己超时了。
	assert.Contains(t, err.Error(), "send quota")
	assert.Equal(t, []string{"a"}, log.list(), "等待发送配额期间不该调用上游")
}

// TestPoolWithoutQPSDoesNotThrottle 是上面那条的对照：没配 qps 时连发三次都必须
// 成功。默认值由配置层填，所以生产路径上"不限速"只可能来自显式配置。
func TestPoolWithoutQPSDoesNotThrottle(t *testing.T) {
	log := &callLog{}
	stub := &stubAdapter{id: "a", log: log, result: &engine.SearchResult{}}
	pooled, err := New("fofa", []Member{member("a", stub)}, Options{})
	require.NoError(t, err)

	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		_, err := pooled.Search(ctx, "q", engine.SearchOptions{})
		cancel()
		require.NoError(t, err)
	}
	assert.Equal(t, []string{"a", "a", "a"}, log.list())
}
