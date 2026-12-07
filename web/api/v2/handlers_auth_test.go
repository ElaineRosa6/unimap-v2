package v2

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/gorilla/mux"
)

type authRouteServerInfo struct{}

func (authRouteServerInfo) GetVersion() string {
	return "test"
}

func (authRouteServerInfo) GetUptime() time.Duration {
	return time.Second
}

func newAuthRouteTestRouter(t *testing.T, permissions []string) (*mux.Router, string) {
	t.Helper()

	keyManager := auth.NewAPIKeyManager("")
	t.Cleanup(keyManager.Stop)

	apiKey, err := keyManager.GenerateAPIKey("route auth test", permissions, time.Hour)
	if err != nil {
		t.Fatalf("failed to generate API key: %v", err)
	}

	handler := NewHandler(nil, authRouteServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, auth.NewAuthMiddleware(keyManager))

	return router, apiKey.Key
}

func TestV2RoutesRequireReadPermissionForReadEndpoints(t *testing.T) {
	router, apiKey := newAuthRouteTestRouter(t, []string{string(auth.PermissionAPIRead)})

	req := httptest.NewRequest(http.MethodGet, "/api/v2/health", nil)
	req.Header.Set("X-API-Key", apiKey)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestV2RoutesRejectReadOnlyKeyForExecuteEndpoints(t *testing.T) {
	router, apiKey := newAuthRouteTestRouter(t, []string{string(auth.PermissionAPIRead)})

	req := httptest.NewRequest(http.MethodPost, "/api/v2/query", strings.NewReader(`{"query":"example.com","engines":["fofa"]}`))
	req.Header.Set("X-API-Key", apiKey)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	// 有效 key 但权限不足 → 403（401 是"key 不对"的语义）。
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "insufficient permissions") {
		t.Fatalf("expected insufficient permissions response, got %q", rec.Body.String())
	}
}

func TestV2RoutesRejectExecuteKeyForWriteEndpoints(t *testing.T) {
	router, apiKey := newAuthRouteTestRouter(t, []string{string(auth.PermissionAPIExecute)})

	req := httptest.NewRequest(http.MethodPost, "/api/v2/auth/fofa/apikey", strings.NewReader(`{"api_key":"secret"}`))
	req.Header.Set("X-API-Key", apiKey)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	// 有效 key 但权限不足 → 403（401 是"key 不对"的语义）。
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "insufficient permissions") {
		t.Fatalf("expected insufficient permissions response, got %q", rec.Body.String())
	}
}
