package auth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyStorageNullEntryAndAtomicSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")
	require.NoError(t, os.WriteFile(path, []byte(`[null, {"id":"k1","key_hash":"h1","status":"active","permissions":["api:read"]}]`), 0o600))

	mgr := NewAPIKeyManager(path)
	defer mgr.Stop()

	require.NotNil(t, mgr.GetAPIKey("k1"))
	assert.Len(t, mgr.ListAPIKeys(), 1)

	_, err := mgr.GenerateAPIKey("test", []string{"api:read"}, time.Hour)
	require.NoError(t, err)
	mgr.Sync()

	reloaded := NewAPIKeyManager(path)
	defer reloaded.Stop()
	assert.Len(t, reloaded.ListAPIKeys(), 2)
}

func TestSaveToStorageKeepsDirtyWhenWriteFails(t *testing.T) {
	dir := t.TempDir()
	// Use a file path whose parent is an existing regular file so MkdirAll fails deterministically.
	blocker := filepath.Join(dir, "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))

	mgr := NewAPIKeyManager(filepath.Join(blocker, "keys.json"))
	defer mgr.Stop()
	mgr.dirty.Store(true)
	mgr.saveToStorage()
	assert.True(t, mgr.dirty.Load(), "dirty flag must remain true when save fails")
}
