package credentials

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
)

func TestManagerPersistsAndHotSwapsAdapters(t *testing.T) {
	dir := t.TempDir()
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	manager, err := NewManager(NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key")), registry, "")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	if err := manager.SetAPIKey(context.Background(), "fofa", "api-secret", "user@example.test"); err != nil {
		t.Fatalf("set API key: %v", err)
	}
	adapter, err := registry.GetAdapter("fofa")
	if err != nil || !adapter.IsAuthenticated() {
		t.Fatalf("adapter was not hot-updated: adapter=%v err=%v", adapter, err)
	}

	manager.Close()
	restoredRegistry := engine.NewEngineRegistry()
	restoredRegistry.Register("fofa", engine.NewFofaAdapter("", ""))
	restored, err := NewManager(NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key")), restoredRegistry, "")
	if err != nil {
		t.Fatalf("restore manager: %v", err)
	}
	defer restored.Close()
	restoredAdapter, err := restoredRegistry.GetAdapter("fofa")
	if err != nil || !restoredAdapter.IsAuthenticated() {
		t.Fatalf("encrypted credentials were not restored: adapter=%v err=%v", restoredAdapter, err)
	}
}

func TestManagerExpiresCookies(t *testing.T) {
	dir := t.TempDir()
	registry := engine.NewEngineRegistry()
	registry.Register("hunter", engine.NewHunterAdapter(""))
	manager, err := NewManager(NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key")), registry, "")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	cookies := []engine.CookieConfig{{Name: "sid", Value: "secret", Domain: ".qianxin.com"}}
	if err := manager.SetCookies(context.Background(), "hunter", cookies, time.Hour); err != nil {
		t.Fatal(err)
	}
	manager.removeExpired(time.Now().Add(2 * time.Hour))
	adapter, err := registry.GetAdapter("hunter")
	if err != nil {
		t.Fatal(err)
	}
	if adapter.IsAuthenticated() {
		t.Fatal("expired cookie adapter remains authenticated")
	}
	loaded, err := manager.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := loaded["hunter"]; exists {
		t.Fatal("expired cookie remains in encrypted store")
	}
}

func TestManagerAllowsThirdPartyFofaWithoutEmail(t *testing.T) {
	dir := t.TempDir()
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapterWithBaseURL("", "", "https://fafaapi.info"))
	manager, err := NewManager(
		NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key")),
		registry,
		"",
		map[string]string{"fofa": "https://fafaapi.info"},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	if err := manager.SetAPIKey(context.Background(), "fofa", "api-secret", ""); err != nil {
		t.Fatalf("set third-party FOFA API key: %v", err)
	}
	adapter, err := registry.GetAdapter("fofa")
	if err != nil || !adapter.IsAuthenticated() {
		t.Fatalf("third-party adapter was not hot-updated: adapter=%v err=%v", adapter, err)
	}
}
