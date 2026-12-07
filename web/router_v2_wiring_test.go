package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
)

func TestNewServerWiresV2ExecutorAndRegistry(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Engines.Fofa.Enabled = true
	cfg.Web.Auth.APIKeyStore = filepath.Join(dir, "api_keys.json")
	cfg.Web.Auth.CredentialStore = filepath.Join(dir, "credentials.enc")
	cfg.Web.Auth.CredentialKeyFile = filepath.Join(dir, "credentials.key")
	server, err := NewServer(8449, cfg)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	server.apiAuth = nil
	defer func() { _ = server.Shutdown(context.Background()) }()

	handler := NewRouter(server).RegisterRoutes()
	req := httptest.NewRequest(http.MethodPost, "/api/v2/search", strings.NewReader(`{"queries":[{"engine":"fofa","query":"title=login"}],"mode":"passive"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code == http.StatusServiceUnavailable {
		t.Fatalf("v2 dependencies were not wired: %s", rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected in-band engine authentication error with HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
