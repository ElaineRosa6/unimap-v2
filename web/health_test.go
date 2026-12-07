package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
)

type healthBody struct {
	Status     string                      `json:"status"`
	ICP        bool                        `json:"icp"`
	PDTools    bool                        `json:"pdtools"`
	Components map[string]health.Component `json:"components"`
}

func readHealth(t *testing.T, srv *Server) healthBody {
	t.Helper()

	rec := httptest.NewRecorder()
	srv.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status code = %d", rec.Code)
	}

	var body healthBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode health response: %v (%s)", err, rec.Body.String())
	}
	return body
}

func TestHealthReportsDisabledOptionalComponentsWithoutFailingLiveness(t *testing.T) {
	srv := &Server{
		startTime: time.Now(),
		icpClient: icp.NewClient(icp.Config{}),
		pdTools:   pdtools.NewManager(pdtools.ToolsConfig{}),
	}

	body := readHealth(t, srv)

	if body.Status != "ok" {
		t.Fatalf("optional components are off but liveness became %q", body.Status)
	}
	if body.ICP || body.PDTools {
		t.Fatalf("disabled components must not report usable: icp=%v pdtools=%v", body.ICP, body.PDTools)
	}
	if got := body.Components["icp"].State; got != health.StateDisabled {
		t.Fatalf("icp state = %q, want %q", got, health.StateDisabled)
	}
	if got := body.Components["pdtools"].State; got != health.StateDisabled {
		t.Fatalf("pdtools state = %q, want %q", got, health.StateDisabled)
	}
}

func TestHealthReportsUninitializedComponentsAsErrorNotUsable(t *testing.T) {
	srv := &Server{startTime: time.Now()}

	body := readHealth(t, srv)

	if body.Status != "ok" {
		t.Fatalf("missing optional component dragged liveness to %q", body.Status)
	}
	if body.ICP || body.PDTools {
		t.Fatalf("nil components must not report usable: icp=%v pdtools=%v", body.ICP, body.PDTools)
	}
	if got := body.Components["icp"].State; got != health.StateError {
		t.Fatalf("icp state = %q, want %q", got, health.StateError)
	}
	if got := body.Components["pdtools"].State; got != health.StateError {
		t.Fatalf("pdtools state = %q, want %q", got, health.StateError)
	}
}

func TestHealthReportsConfiguredICPAsUsableButUnverified(t *testing.T) {
	srv := &Server{
		startTime: time.Now(),
		icpClient: icp.NewClient(icp.Config{Enabled: true, BaseURL: "http://127.0.0.1:16181"}),
		pdTools:   pdtools.NewManager(pdtools.ToolsConfig{}),
	}

	body := readHealth(t, srv)

	if !body.ICP {
		t.Fatal("configured ICP should be usable")
	}
	if got := body.Components["icp"].State; got != health.StateUnverified {
		t.Fatalf("icp state = %q, want %q", got, health.StateUnverified)
	}
}

func TestHealthReportsPDToolsMissingDependencyAsPartialAvailability(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "subfinder")
	if runtime.GOOS == "windows" {
		ready += ".exe"
	}
	if err := os.WriteFile(ready, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	srv := &Server{
		startTime: time.Now(),
		icpClient: icp.NewClient(icp.Config{}),
		pdTools: pdtools.NewManager(pdtools.ToolsConfig{
			Subfinder: pdtools.ToolConfig{Enabled: true, BinaryPath: ready},
			Nuclei:    pdtools.ToolConfig{Enabled: true, BinaryPath: "unimap-not-installed-pdtool"},
		}),
	}

	body := readHealth(t, srv)

	if body.Status != "ok" {
		t.Fatalf("missing single tool dragged liveness to %q", body.Status)
	}
	if !body.PDTools {
		t.Fatal("one ready tool should keep the pdtools component usable")
	}
	if got := body.Components["pdtools"].State; got != health.StatePartial {
		t.Fatalf("pdtools state = %q, want %q", got, health.StatePartial)
	}
	if got := body.Components["pdtools"].Tools["nuclei"].State; got != health.StateMissingDependency {
		t.Fatalf("nuclei state = %q, want %q", got, health.StateMissingDependency)
	}
}

// 普通健康检查不能消耗付费额度：一次 /health 不能向上游发出任何查询。
func TestHealthDoesNotQueryICPUpstream(t *testing.T) {
	var hits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"code":200,"params":{"list":[],"total":0}}`))
	}))
	defer upstream.Close()

	srv := &Server{
		startTime: time.Now(),
		icpClient: icp.NewClient(icp.Config{Enabled: true, BaseURL: upstream.URL}),
		pdTools:   pdtools.NewManager(pdtools.ToolsConfig{}),
	}

	readHealth(t, srv)

	if hits != 0 {
		t.Fatalf("health check issued %d upstream request(s)", hits)
	}
}
