package v2

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type quotaTestAdapter struct {
	name          string
	authenticated bool
	quotaErr      error
}

func (a *quotaTestAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: a.name, Enabled: true}
}

func (a *quotaTestAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: a.name}
}

func (a *quotaTestAdapter) Authenticate(context.Context) error { return nil }

func (a *quotaTestAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	return &engine.SearchResult{Assets: []*model.Asset{}}, nil
}

func (a *quotaTestAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	if a.quotaErr != nil {
		return nil, a.quotaErr
	}
	return &engine.QuotaStatus{Engine: a.name, HasAPIKey: a.authenticated}, nil
}

func (a *quotaTestAdapter) IsAuthenticated() bool { return a.authenticated }
func (a *quotaTestAdapter) SetProxy(string)       {}

func decodeJSON(rec *httptest.ResponseRecorder, target interface{}) error {
	return json.NewDecoder(rec.Body).Decode(target)
}

func TestQuotaEndpointsExposeRegisteredUnauthenticatedAndMissingStates(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("auth", &quotaTestAdapter{name: "auth", authenticated: true})
	registry.Register("guest", &quotaTestAdapter{name: "guest"})

	handler := NewHandler(service.NewV2QueryService(registry), authRouteServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/quota", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var aggregate APIResponse
	require.NoError(t, decodeJSON(rec, &aggregate))
	data := aggregate.Data.(map[string]interface{})
	quotas := data["quotas"].([]interface{})
	require.Len(t, quotas, 2)
	assert.Equal(t, "auth", quotas[0].(map[string]interface{})["engine"])
	assert.Equal(t, "guest", quotas[1].(map[string]interface{})["engine"])

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/quota/guest", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/quota/missing", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), `"code":"engine_not_found"`)
}

func TestQuotaEndpointReportsRemoteFailureSeparately(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("broken", &quotaTestAdapter{name: "broken", authenticated: true, quotaErr: errors.New("quota backend unavailable")})

	handler := NewHandler(service.NewV2QueryService(registry), authRouteServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/quota/broken", nil))

	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Contains(t, rec.Body.String(), `"code":"quota_query_failed"`)
}
