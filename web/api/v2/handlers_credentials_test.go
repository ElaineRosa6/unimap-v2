package v2

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/credentials"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/gorilla/mux"
)

func TestSetAPIKeyEncryptsAndHotUpdatesAdapter(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "credentials.enc")
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("", ""))
	manager, err := credentials.NewManager(credentials.NewStore(storePath, filepath.Join(dir, "credentials.key")), registry, credentials.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	handler := NewHandler(nil, nil)
	handler.SetRegistry(registry)
	handler.SetCredentialManager(manager)
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v2/auth/fofa/apikey", strings.NewReader(`{"api_key":"top-secret","email":"user@example.test"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	adapter, _ := registry.GetAdapter("fofa")
	if !adapter.IsAuthenticated() {
		t.Fatal("FOFA adapter was not hot-updated")
	}
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("top-secret")) || bytes.Contains(raw, []byte("user@example.test")) {
		t.Fatal("credential API persisted plaintext secrets")
	}
}

// Cookie 槽位随决议一起移除：路由是"不存在"，而不是"存在但被拒"。
func TestSetCookiesRouteIsGone(t *testing.T) {
	handler := NewHandler(nil, authRouteServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v2/auth/hunter/cookies", strings.NewReader(`{"cookies":{"sid":"cookie-secret"},"ttl":3600}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for the removed cookies route, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSetThirdPartyFofaAPIKeyWithoutEmail(t *testing.T) {
	dir := t.TempDir()
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapterWithBaseURL("", "", "https://fafaapi.info"))
	manager, err := credentials.NewManager(
		credentials.NewStore(filepath.Join(dir, "credentials.enc"), filepath.Join(dir, "credentials.key")),
		registry,
		credentials.Config{BaseURLs: map[string]string{"fofa": "https://fafaapi.info"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	handler := NewHandler(nil, nil)
	handler.SetRegistry(registry)
	handler.SetCredentialManager(manager)
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v2/auth/fofa/apikey", strings.NewReader(`{"api_key":"top-secret"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	adapter, _ := registry.GetAdapter("fofa")
	if !adapter.IsAuthenticated() {
		t.Fatal("third-party FOFA adapter was not hot-updated")
	}
}
