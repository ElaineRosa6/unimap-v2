package engine_test

import (
	"context"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngineRegistry_RegisterAndGet(t *testing.T) {
	registry := engine.NewEngineRegistry()

	adapter := engine.NewFofaAdapter("test-key", "test@email.com")
	registry.Register("fofa", adapter)

	assert.True(t, registry.HasAdapter("fofa"))

	got, err := registry.GetAdapter("fofa")
	assert.NoError(t, err)
	assert.Equal(t, "fofa", got.Meta().Name)
}

func TestEngineRegistry_ListAdapters(t *testing.T) {
	registry := engine.NewEngineRegistry()

	registry.Register("fofa", engine.NewFofaAdapter("key", "email"))
	registry.Register("hunter", engine.NewHunterAdapter("key"))

	adapters := registry.ListAdapters()
	assert.Len(t, adapters, 2)
	assert.Contains(t, adapters, "fofa")
	assert.Contains(t, adapters, "hunter")
}

func TestEngineRegistry_GetNotFound(t *testing.T) {
	registry := engine.NewEngineRegistry()

	_, err := registry.GetAdapter("nonexistent")
	assert.Error(t, err)
	assert.Equal(t, engine.ErrAdapterNotFound, err)
}

func TestFofaAdapter_Meta(t *testing.T) {
	adapter := engine.NewFofaAdapter("key", "email")
	meta := adapter.Meta()

	assert.Equal(t, "fofa", meta.Name)
	assert.Equal(t, engine.EngineTypeBoth, meta.Type)
	assert.Equal(t, engine.AuthMethodAPIKey, meta.AuthMethod)
	assert.True(t, meta.Enabled)
}

func TestFofaAdapter_Authentication(t *testing.T) {
	adapter := engine.NewFofaAdapter("key", "email")
	assert.True(t, adapter.IsAuthenticated())

	emptyAdapter := engine.NewFofaAdapter("", "")
	assert.False(t, emptyAdapter.IsAuthenticated())
}

func TestHunterAdapter_Meta(t *testing.T) {
	adapter := engine.NewHunterAdapter("key")
	meta := adapter.Meta()

	assert.Equal(t, "hunter", meta.Name)
	assert.Equal(t, engine.EngineTypeBoth, meta.Type)
	assert.True(t, meta.Enabled)
}

func TestZoomEyeAdapter_Meta(t *testing.T) {
	adapter := engine.NewZoomEyeAdapter("key")
	meta := adapter.Meta()

	assert.Equal(t, "zoomeye", meta.Name)
	assert.Equal(t, engine.EngineTypeBoth, meta.Type)
}

func TestQuakeAdapter_Meta(t *testing.T) {
	adapter := engine.NewQuakeAdapter("key")
	meta := adapter.Meta()

	assert.Equal(t, "quake", meta.Name)
	assert.Equal(t, engine.EngineTypeBoth, meta.Type)
}

func TestEngineRegistry_GetQuotaStatusIncludesRegisteredUnauthenticatedAdapter(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))

	status := registry.GetQuotaStatus(context.Background())
	quota, ok := status["fofa"]
	require.True(t, ok)
	assert.Equal(t, "fofa", quota.Engine)
	assert.False(t, quota.HasAPIKey)
	assert.False(t, quota.IsBrowserLogged)
}

func TestEngineRegistry_GetQuotaStatusForDistinguishesMissingAdapter(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))

	quota, err := registry.GetQuotaStatusFor(context.Background(), "fofa")
	require.NoError(t, err)
	assert.Equal(t, "fofa", quota.Engine)

	_, err = registry.GetQuotaStatusFor(context.Background(), "missing")
	assert.ErrorIs(t, err, engine.ErrAdapterNotFound)
}
