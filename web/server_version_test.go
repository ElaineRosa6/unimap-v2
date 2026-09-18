package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
)

func TestHealthReportsBinaryBuildMetadata(t *testing.T) {
	srv := &Server{startTime: time.Now()}
	rec := httptest.NewRecorder()
	srv.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	var body struct {
		Status  string          `json:"status"`
		Version string          `json:"version"`
		Build   appversion.Info `json:"build"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || body.Status != "ok" || body.Version != appversion.Short() || body.Build != appversion.Current() {
		t.Fatalf("unexpected health response: %s", rec.Body.String())
	}
}
