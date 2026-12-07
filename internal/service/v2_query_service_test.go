package service_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

// mockAdapter is a minimal in-memory engine adapter used to exercise the
// query service without any network access. It counts how many times Search
// is invoked so tests can assert cache behaviour.
type mockAdapter struct {
	name        string
	searchCalls int32
	assets      []*model.Asset
	delay       time.Duration
}

type recordingStore struct {
	records []*service.PersistedQuery
}

func (s *recordingStore) Save(_ context.Context, record *service.PersistedQuery) error {
	s.records = append(s.records, record)
	return nil
}

func newMockAdapter(name string, assets []*model.Asset) *mockAdapter {
	return &mockAdapter{name: name, assets: assets}
}

func (m *mockAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{
		Name:    m.name,
		Type:    engine.EngineTypeAPI,
		Enabled: true,
	}
}

func (m *mockAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: m.name}
}

func (m *mockAdapter) Authenticate(ctx context.Context) error { return nil }

func (m *mockAdapter) Search(ctx context.Context, query string, opts engine.SearchOptions) (*engine.SearchResult, error) {
	atomic.AddInt32(&m.searchCalls, 1)
	if m.delay > 0 {
		select {
		case <-time.After(m.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	result := &engine.SearchResult{
		Assets: m.assets,
		Pagination: engine.Pagination{
			UpstreamTotal:      len(m.assets),
			UpstreamTotalKnown: true,
		},
	}
	result.FinishPagination()
	return result, nil
}

func (m *mockAdapter) GetQuota(ctx context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: m.name}, nil
}

func (m *mockAdapter) SetProxy(proxyURL string) {}

func (m *mockAdapter) IsAuthenticated() bool { return true }

func (m *mockAdapter) calls() int { return int(atomic.LoadInt32(&m.searchCalls)) }

func TestExecuteNativeQuery_EmptyQueries(t *testing.T) {
	svc := service.NewV2QueryService(engine.NewEngineRegistry())

	resp, err := svc.ExecuteNativeQuery(context.Background(), map[string]string{}, 50)

	assert.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "at least one engine query")
}

func TestExecuteNativeQuery_UnknownEngine(t *testing.T) {
	svc := service.NewV2QueryService(engine.NewEngineRegistry())

	resp, err := svc.ExecuteNativeQuery(context.Background(), map[string]string{
		"no-such-engine": "app=nginx",
	}, 50)

	// The call succeeds overall; the missing engine is reported in-band.
	require.NoError(t, err)
	require.NotNil(t, resp)

	assert.Empty(t, resp.Assets)
	assert.Equal(t, 0, resp.TotalCount)
	assert.NotEmpty(t, resp.Errors)
	assert.Contains(t, resp.Errors[0], "no-such-engine")
}

func TestGetAvailableEngines_Empty(t *testing.T) {
	svc := service.NewV2QueryService(engine.NewEngineRegistry())

	engines := svc.GetAvailableEngines()

	assert.NotNil(t, engines)
	assert.Empty(t, engines)
}

func TestQueryCache(t *testing.T) {
	registry := engine.NewEngineRegistry()
	mock := newMockAdapter("mock", []*model.Asset{
		{IP: "10.0.0.1", Port: 80, Protocol: "http", Host: "example.com", Source: "mock"},
		{IP: "10.0.0.2", Port: 443, Protocol: "https", Host: "example.org", Source: "mock"},
	})
	registry.Register("mock", mock)

	svc := service.NewV2QueryService(registry)
	queries := map[string]string{"mock": "app=nginx"}

	// First call: should hit the engine.
	first, err := svc.ExecuteNativeQuery(context.Background(), queries, 50)
	require.NoError(t, err)
	require.NotNil(t, first)
	assert.Equal(t, 2, first.TotalCount)
	assert.Empty(t, first.Errors)
	assert.Equal(t, 1, mock.calls(), "first call should invoke the engine once")

	// Second identical call: should be served from cache, no new engine call.
	second, err := svc.ExecuteNativeQuery(context.Background(), queries, 50)
	require.NoError(t, err)
	require.NotNil(t, second)

	assert.Equal(t, 1, mock.calls(), "second identical call must be served from cache")
	assert.Equal(t, first.TotalCount, second.TotalCount)
	assert.Equal(t, first.Assets, second.Assets)

	// Callers must not be able to mutate the cached object graph.
	// Do not assert Assets[0]: processor used to emit equal-score assets in
	// map-iteration order, so [0] may be 10.0.0.1 or 10.0.0.2. Isolation is
	// proven by the cached IP *set* remaining the originals, not the mutants.
	require.Len(t, first.Assets, 2)
	require.Len(t, first.ProcessedAssets, 2)
	require.Len(t, second.Assets, 2)
	require.Len(t, second.ProcessedAssets, 2)
	first.Assets[0].IP = "mutated"
	first.ProcessedAssets[0].IP = "mutated"
	second.Assets[0].IP = "mutated-again"
	second.ProcessedAssets[0].IP = "mutated-again"
	third, err := svc.ExecuteNativeQuery(context.Background(), queries, 50)
	require.NoError(t, err)
	require.Len(t, third.Assets, 2)
	require.Len(t, third.ProcessedAssets, 2)

	wantIPs := []string{"10.0.0.1", "10.0.0.2"}
	gotAssets := make([]string, len(third.Assets))
	for i := range third.Assets {
		gotAssets[i] = third.Assets[i].IP
	}
	gotProcessed := make([]string, len(third.ProcessedAssets))
	for i, asset := range third.ProcessedAssets {
		gotProcessed[i] = asset.IP
	}
	assert.ElementsMatch(t, wantIPs, gotAssets)
	assert.ElementsMatch(t, wantIPs, gotProcessed)
	assert.NotContains(t, gotAssets, "mutated")
	assert.NotContains(t, gotAssets, "mutated-again")
	assert.NotContains(t, gotProcessed, "mutated")
	assert.NotContains(t, gotProcessed, "mutated-again")
	assert.Equal(t, 1, mock.calls())
}

func TestExecuteNativeQueryPersistsNonCachedResult(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("mock", newMockAdapter("mock", []*model.Asset{{IP: "127.0.0.1", Port: 443, Source: "mock"}}))
	store := &recordingStore{}
	svc := service.NewV2QueryService(registry)
	svc.SetResultStore(store)
	queries := map[string]string{"mock": "port=443"}

	if _, err := svc.ExecuteNativeQuery(context.Background(), queries, 10); err != nil {
		t.Fatal(err)
	}
	if len(store.records) != 1 || store.records[0].Response.TotalCount != 1 || store.records[0].Queries["mock"] != "port=443" {
		t.Fatalf("unexpected persisted record: %+v", store.records)
	}
	if _, err := svc.ExecuteNativeQuery(context.Background(), queries, 10); err != nil {
		t.Fatal(err)
	}
	if len(store.records) != 1 {
		t.Fatalf("cached query should not create another durable record, got %d", len(store.records))
	}
}

func TestPreviewDoesNotContactEngine(t *testing.T) {
	registry := engine.NewEngineRegistry()
	mock := newMockAdapter("mock", nil)
	registry.Register("mock", mock)
	svc := service.NewV2QueryService(registry)

	plan := svc.Preview(service.QueryRequest{Queries: map[string]string{"mock": "port=443"}})

	require.Len(t, plan.Engines, 1)
	assert.Equal(t, "mock", plan.Engines[0].Engine)
	assert.Equal(t, 0, mock.calls(), "route preview must not issue auth, quota, or search calls")
}

func TestAsyncQueryLifecycleAndCancellation(t *testing.T) {
	registry := engine.NewEngineRegistry()
	mock := newMockAdapter("mock", []*model.Asset{{IP: "127.0.0.1", Port: 443, Source: "mock"}})
	registry.Register("mock", mock)
	manager := service.NewAsyncQueryManager(service.NewV2QueryService(registry))

	task, err := manager.Start(service.QueryRequest{Queries: map[string]string{"mock": "port=443"}}, time.Second)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		current, ok := manager.Get(task.ID)
		return ok && current.Status == service.TaskSucceeded && current.Result.TotalCount == 1 && current.Progress == 100
	}, time.Second, 10*time.Millisecond)

	mock.delay = time.Second
	cancelTask, err := manager.Start(service.QueryRequest{Queries: map[string]string{"mock": "different-query"}}, 2*time.Second)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		current, _ := manager.Get(cancelTask.ID)
		return current.Status == service.TaskRunning
	}, time.Second, 10*time.Millisecond)
	canceled, ok := manager.Cancel(cancelTask.ID)
	require.True(t, ok)
	assert.Equal(t, service.TaskCanceled, canceled.Status)
	assert.Equal(t, 100, canceled.Progress)
}

func TestQueryCacheSeparatesDelimiterCollisionsAndDeepCopiesHosts(t *testing.T) {
	registry := engine.NewEngineRegistry()
	fofaMock := newMockAdapter("fofa", []*model.Asset{
		{IP: "1.1.1.1", Port: 80, Host: "a.example.com", Source: "fofa"},
		{IP: "1.1.1.1", Port: 80, Host: "c.example.com", Source: "fofa"},
	})
	hunterMock := newMockAdapter("hunter", []*model.Asset{{IP: "2.2.2.2", Port: 443, Host: "b.example.com", Source: "hunter"}})
	registry.Register("fofa", fofaMock)
	registry.Register("hunter", hunterMock)
	svc := service.NewV2QueryService(registry)

	// Different engine map splits must not collide even if unescaped concatenation matches.
	r1, err := svc.Execute(context.Background(), service.QueryRequest{
		Queries: map[string]string{"fofa": "x;hunter=y"},
	})
	require.NoError(t, err)
	assert.False(t, r1.Cached)

	r2, err := svc.Execute(context.Background(), service.QueryRequest{
		Queries: map[string]string{"fofa": "x", "hunter": "y"},
	})
	require.NoError(t, err)
	assert.False(t, r2.Cached, "delimiter collision must not hit prior cache entry")

	// Mutating returned ProcessedAssets Hosts/Sources must not corrupt cached entry.
	require.NotEmpty(t, r1.ProcessedAssets)
	require.NotEmpty(t, r1.ProcessedAssets[0].Hosts)
	origHost := r1.ProcessedAssets[0].Hosts[0].Host
	r1.ProcessedAssets[0].Hosts[0].Host = "mutated.invalid"
	if len(r1.ProcessedAssets[0].Hosts[0].Sources) > 0 {
		r1.ProcessedAssets[0].Hosts[0].Sources[0] = "mutated"
	}

	r1Again, err := svc.Execute(context.Background(), service.QueryRequest{
		Queries: map[string]string{"fofa": "x;hunter=y"},
	})
	require.NoError(t, err)
	assert.True(t, r1Again.Cached)
	assert.Equal(t, origHost, r1Again.ProcessedAssets[0].Hosts[0].Host)
	if len(r1Again.ProcessedAssets[0].Hosts[0].Sources) > 0 {
		assert.Equal(t, "fofa", r1Again.ProcessedAssets[0].Hosts[0].Sources[0])
	}
}
