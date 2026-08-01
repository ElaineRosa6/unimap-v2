package v2

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newQueryFeatureRouter() *mux.Router {
	registry := engine.NewEngineRegistry()
	handler := NewHandler(service.NewV2QueryService(registry), authRouteServerInfo{})
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	return router
}

func TestRoutePreviewReportsPlanWithoutExecution(t *testing.T) {
	router := newQueryFeatureRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v2/route/preview", bytes.NewBufferString(`{"queries":{"mock":"port=443"},"mode":"passive"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"reason":"engine is not registered"`)
}

func TestAsyncQueryReturnsTrackableTask(t *testing.T) {
	router := newQueryFeatureRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v2/query/async", bytes.NewBufferString(`{"queries":{"mock":"port=443"},"timeout_seconds":1}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code)
	location := rec.Header().Get("Location")
	require.True(t, strings.HasPrefix(location, "/api/v2/query/tasks/query-"))

	require.Eventually(t, func() bool {
		getRec := httptest.NewRecorder()
		router.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, location, nil))
		if getRec.Code != http.StatusOK {
			return false
		}
		var body map[string]interface{}
		if json.Unmarshal(getRec.Body.Bytes(), &body) != nil {
			return false
		}
		return strings.Contains(getRec.Body.String(), `"progress":100`)
	}, time.Second, 10*time.Millisecond)
}
