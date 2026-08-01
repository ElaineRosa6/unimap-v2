package credentials

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

func TestStoreEncryptsAndReloadsCredentials(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key"))
	records := map[string]Record{
		"fofa": {Engine: "fofa", Method: "api_key", APIKey: "secret-api-key", Email: "user@example.test", UpdatedAt: time.Now()},
	}
	if err := store.Save(records); err != nil {
		t.Fatalf("save credentials: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "credentials.enc"))
	if err != nil {
		t.Fatalf("read encrypted file: %v", err)
	}
	if bytes.Contains(raw, []byte("secret-api-key")) || bytes.Contains(raw, []byte("user@example.test")) {
		t.Fatal("credential store contains plaintext secrets")
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("load credentials: %v", err)
	}
	if loaded["fofa"].APIKey != records["fofa"].APIKey || loaded["fofa"].Email != records["fofa"].Email {
		t.Fatalf("unexpected loaded record: %+v", loaded["fofa"])
	}

	loaded["hunter"] = Record{Engine: "hunter", Method: "cookie", Cookies: []engine.CookieConfig{{Name: "sid", Value: "cookie-secret"}}, UpdatedAt: time.Now()}
	if err := store.Save(loaded); err != nil {
		t.Fatalf("replace credentials: %v", err)
	}
	loadedAgain, err := store.Load()
	if err != nil {
		t.Fatalf("reload replaced credentials: %v", err)
	}
	if len(loadedAgain) != 2 || loadedAgain["hunter"].Cookies[0].Value != "cookie-secret" {
		t.Fatalf("unexpected replaced records: %+v", loadedAgain)
	}
}

func TestStoreRejectsWrongKey(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key"))
	if err := store.Save(map[string]Record{"quake": {Engine: "quake", Method: "api_key", APIKey: "secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected decryption failure with wrong key")
	}
}

func TestStoreRecoversInterruptedReplacementFromBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.enc")
	store := NewStore(path, filepath.Join(dir, "credentials.key"))
	if err := store.Save(map[string]Record{"hunter": {Engine: "hunter", Method: "api_key", APIKey: "secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("recover backup: %v", err)
	}
	if loaded["hunter"].APIKey != "secret" {
		t.Fatalf("unexpected recovered data: %+v", loaded)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("backup was not restored to primary path: %v", err)
	}
}
