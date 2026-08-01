package service_test

import (
	"context"
	"sync/atomic"
	"testing"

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
	return &engine.SearchResult{
		Assets: m.assets,
		Total:  len(m.assets),
	}, nil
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
