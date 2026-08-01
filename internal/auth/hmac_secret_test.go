package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCreateHMACSecretFileIsStableAndPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets", "hmac.key")
	first, err := createHMACSecretFile(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := createHMACSecretFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 || !bytes.Equal(first, second) {
		t.Fatalf("secret was not stable: first=%d second=%d", len(first), len(second))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("secret mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestStopFlushesGeneratedAPIKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	manager := NewAPIKeyManager(path)
	generated, err := manager.GenerateAPIKey("stop-flush", []string{"api:read"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	manager.Stop()

	reloaded := NewAPIKeyManager(path)
	defer reloaded.Stop()
	validated, err := reloaded.ValidateAPIKey(generated.Key)
	if err != nil {
		t.Fatal(err)
	}
	if validated.ID != generated.ID {
		t.Fatalf("reloaded key ID = %q, want %q", validated.ID, generated.ID)
	}
}
