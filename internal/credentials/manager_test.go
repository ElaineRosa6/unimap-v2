package credentials

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	return NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key"))
}

func pooledAdapter(t *testing.T, registry *engine.EngineRegistry, name string) *pool.Pool {
	t.Helper()
	adapter, err := registry.GetAdapter(name)
	require.NoError(t, err)
	pooled, ok := adapter.(*pool.Pool)
	require.True(t, ok, "引擎 %s 应该注册成凭据池，实际是 %T", name, adapter)
	return pooled
}

// testPool 按 runtime 装配时的方式用槽位建一个池，让测试里的"配置池"和真实
// 启动路径一致：引擎在 registry 里先是池，第一次热更新才有东西可以接着用。
func testPool(t *testing.T, name string, records []Record) *pool.Pool {
	t.Helper()
	members := make([]pool.Member, 0, len(records))
	for _, record := range records {
		adapter, err := BuildAdapter(record, nil)
		require.NoError(t, err)
		members = append(members, pool.Member{ID: record.ID, Adapter: adapter, QuotaGroup: record.QuotaGroup})
	}
	pooled, err := pool.New(name, members, pool.Options{})
	require.NoError(t, err)
	return pooled
}

func TestManagerPersistsAndHotSwapsAdapters(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	manager, err := NewManager(store, registry, Config{})
	require.NoError(t, err)
	defer manager.Close()

	require.NoError(t, manager.SetAPIKey(context.Background(), "fofa", "api-secret", "user@example.test"))
	adapter, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	assert.True(t, adapter.IsAuthenticated())

	manager.Close()
	restoredRegistry := engine.NewEngineRegistry()
	restoredRegistry.Register("fofa", engine.NewFofaAdapter("", ""))
	restored, err := NewManager(store, restoredRegistry, Config{})
	require.NoError(t, err)
	defer restored.Close()
	restoredAdapter, err := restoredRegistry.GetAdapter("fofa")
	require.NoError(t, err)
	assert.True(t, restoredAdapter.IsAuthenticated(), "加密存储里的凭据必须被恢复")
}

func TestManagerExpiresCookies(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("hunter", engine.NewHunterAdapter(""))
	manager, err := NewManager(store, registry, Config{})
	require.NoError(t, err)
	defer manager.Close()
	cookies := []engine.CookieConfig{{Name: "sid", Value: "secret", Domain: ".qianxin.com"}}
	require.NoError(t, manager.SetCookies(context.Background(), "hunter", cookies, time.Hour))

	manager.removeExpired(time.Now().Add(2 * time.Hour))

	adapter, err := registry.GetAdapter("hunter")
	require.NoError(t, err)
	assert.False(t, adapter.IsAuthenticated(), "过期的 Cookie 槽位不能再参与认证")
	loaded, err := store.Load()
	require.NoError(t, err)
	assert.NotContains(t, loaded, "hunter", "过期槽位不该留在存储里")
}

func TestManagerAllowsThirdPartyFofaWithoutEmail(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapterWithBaseURL("", "", "https://fafaapi.info"))
	manager, err := NewManager(store, registry, Config{BaseURLs: map[string]string{"fofa": "https://fafaapi.info"}})
	require.NoError(t, err)
	defer manager.Close()

	require.NoError(t, manager.SetAPIKey(context.Background(), "fofa", "api-secret", ""))
	adapter, err := registry.GetAdapter("fofa")
	require.NoError(t, err)
	assert.True(t, adapter.IsAuthenticated())
}

// 旧接口只替换 legacy 槽位：配置里用 credentials 声明的其他成员必须还在池子里。
func TestManagerLegacySlotUpdateKeepsConfiguredPoolMembers(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	base := map[string][]Record{
		"fofa": {
			{ID: LegacyCredentialID("fofa"), Engine: "fofa", Method: "api_key", APIKey: "config-key", Email: "user@example.test"},
			{ID: "fofa#0", Engine: "fofa", Method: "api_key", APIKey: "second-key", Email: "user@example.test"},
			{ID: "fofa#1", Engine: "fofa", Method: "api_key", APIKey: "third-key", Email: "user@example.test"},
		},
	}
	manager, err := NewManager(store, registry, Config{BaseRecords: base})
	require.NoError(t, err)
	defer manager.Close()

	require.NoError(t, manager.SetAPIKey(context.Background(), "fofa", "runtime-key", "user@example.test"))

	pooled := pooledAdapter(t, registry, "fofa")
	assert.Equal(t, []string{"fofa#legacy", "fofa#0", "fofa#1"}, pooled.IDs(), "换掉 legacy 槽位不该动其他成员")

	slots := manager.slotsFor("fofa")
	require.Len(t, slots, 3)
	assert.Equal(t, "runtime-key", slots[0].APIKey, "legacy 槽位被接口调用替换")
	assert.Equal(t, "second-key", slots[1].APIKey)
	assert.Equal(t, "third-key", slots[2].APIKey)

	// 存储里只有被改过的那一个槽位：配置文件的凭据不会被抄进加密文件。
	stored, err := store.Load()
	require.NoError(t, err)
	require.Len(t, stored["fofa"], 1)
	assert.Equal(t, LegacyCredentialID("fofa"), stored["fofa"][0].ID)
	assert.Equal(t, "runtime-key", stored["fofa"][0].APIKey)
}

// 过期槽位只影响自己：legacy 槽位到期后，配置里的其他成员继续提供服务。
func TestManagerExpiredSlotDoesNotAffectOtherMembers(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	base := map[string][]Record{
		"fofa": {
			{ID: "fofa#0", Engine: "fofa", Method: "api_key", APIKey: "second-key", Email: "user@example.test"},
			{ID: "fofa#1", Engine: "fofa", Method: "api_key", APIKey: "third-key", Email: "user@example.test"},
		},
	}
	manager, err := NewManager(store, registry, Config{BaseRecords: base})
	require.NoError(t, err)
	defer manager.Close()

	cookies := []engine.CookieConfig{{Name: "sid", Value: "secret", Domain: ".fofa.info"}}
	require.NoError(t, manager.SetCookies(context.Background(), "fofa", cookies, time.Hour))
	assert.Equal(t, []string{"fofa#legacy", "fofa#0", "fofa#1"}, pooledAdapter(t, registry, "fofa").IDs())

	manager.removeExpired(time.Now().Add(2 * time.Hour))

	pooled := pooledAdapter(t, registry, "fofa")
	assert.Equal(t, []string{"fofa#0", "fofa#1"}, pooled.IDs(), "只有过期的那个槽位消失")
	assert.True(t, pooled.IsAuthenticated(), "其他成员还在，引擎不该变成未认证")
	stored, err := store.Load()
	require.NoError(t, err)
	assert.NotContains(t, stored, "fofa", "没有覆盖槽位之后存储里不该留空引擎")
}

// 存储里的槽位按 id 覆盖配置里的同 id 槽位，并保持它在池子里的位置。
func TestManagerStoredSlotOverridesConfiguredSlotByID(t *testing.T) {
	store := newTestStore(t)
	require.NoError(t, store.Save(map[string][]Record{
		"fofa": {{ID: "fofa#1", Engine: "fofa", Method: "api_key", APIKey: "stored-key", Email: "user@example.test"}},
	}))
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	base := map[string][]Record{
		"fofa": {
			{ID: LegacyCredentialID("fofa"), Engine: "fofa", Method: "api_key", APIKey: "config-key", Email: "user@example.test"},
			{ID: "fofa#0", Engine: "fofa", Method: "api_key", APIKey: "second-key", Email: "user@example.test"},
			{ID: "fofa#1", Engine: "fofa", Method: "api_key", APIKey: "third-key", Email: "user@example.test"},
		},
	}
	manager, err := NewManager(store, registry, Config{BaseRecords: base})
	require.NoError(t, err)
	defer manager.Close()

	pooled := pooledAdapter(t, registry, "fofa")
	assert.Equal(t, []string{"fofa#legacy", "fofa#0", "fofa#1"}, pooled.IDs())

	slots := manager.slotsFor("fofa")
	require.Len(t, slots, 3)
	assert.Equal(t, "config-key", slots[0].APIKey)
	assert.Equal(t, "second-key", slots[1].APIKey)
	assert.Equal(t, "stored-key", slots[2].APIKey, "同 id 的存储槽位覆盖配置槽位")
}

// 没有配置槽位、存储里只有一个覆盖槽位时，池子只有一个成员，而不是被复制两份。
func TestManagerSingleStoredSlotYieldsSingleMemberPool(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("quake", engine.NewQuakeAdapter(""))
	manager, err := NewManager(store, registry, Config{})
	require.NoError(t, err)
	defer manager.Close()

	require.NoError(t, manager.SetAPIKey(context.Background(), "quake", "quake-key", ""))
	assert.Equal(t, []string{LegacyCredentialID("quake")}, pooledAdapter(t, registry, "quake").IDs())
}

// 没有可用凭据的引擎仍然注册，只是未认证：引擎"不存在"和"没配 Key"是两件事。
func TestManagerRegistersUnauthenticatedAdapterWhenNothingIsLeft(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	registry.Register("quake", engine.NewQuakeAdapter(""))
	manager, err := NewManager(store, registry, Config{})
	require.NoError(t, err)
	defer manager.Close()

	require.NoError(t, manager.SetCookies(context.Background(), "quake", []engine.CookieConfig{{Name: "sid", Value: "v", Domain: ".360.cn"}}, time.Hour))
	manager.removeExpired(time.Now().Add(2 * time.Hour))

	adapter, err := registry.GetAdapter("quake")
	require.NoError(t, err)
	_, isPool := adapter.(*pool.Pool)
	assert.False(t, isPool, "没有成员时不该留下一个空池")
	assert.False(t, adapter.IsAuthenticated())
}

func TestManagerSkipsEnginesWithoutRegisteredAdapter(t *testing.T) {
	store := newTestStore(t)
	require.NoError(t, store.Save(map[string][]Record{
		"hunter": {{ID: LegacyCredentialID("hunter"), Engine: "hunter", Method: "api_key", APIKey: "key"}},
	}))
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	manager, err := NewManager(store, registry, Config{})
	require.NoError(t, err)
	defer manager.Close()

	assert.True(t, registry.HasAdapter("fofa"))
	assert.False(t, registry.HasAdapter("hunter"), "未启用的引擎不该因为存储里有记录就被注册")
}

func TestManagerKeepsPoolMemoryAcrossHotUpdates(t *testing.T) {
	store := newTestStore(t)
	registry := engine.NewEngineRegistry()
	base := map[string][]Record{
		"fofa": {
			{ID: "fofa#0", Engine: "fofa", Method: "api_key", APIKey: "second-key", Email: "user@example.test"},
		},
	}
	registry.Register("fofa", testPool(t, "fofa", base["fofa"]))
	manager, err := NewManager(store, registry, Config{BaseRecords: base})
	require.NoError(t, err)
	defer manager.Close()

	pooled := pooledAdapter(t, registry, "fofa")
	pooled.Memory().MarkFailure("fofa", pool.Member{ID: "fofa#0"}, &engine.CredentialError{Engine: "fofa", Kind: engine.FailureInvalidCredential}, time.Now())

	require.NoError(t, manager.SetAPIKey(context.Background(), "fofa", "runtime-key", "user@example.test"))

	updated := pooledAdapter(t, registry, "fofa")
	assert.False(t, updated.Memory().Usable("fofa", "fofa#0", "", time.Now()),
		"热更新换掉的是池对象，不该把\"哪把 Key 坏了\"一起忘掉")
	assert.Same(t, pooled.Memory(), updated.Memory())
}
