package engine_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/unimap-icp-hunter/project/internal/engine"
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
