package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

// defaultFofaResults is the canonical two-asset result set used by the passive
// and service tests. Fields match the FOFA "fields" request order:
// ip,port,protocol,host,title,server,header,country,region,city
var defaultFofaResults = [][]string{
	{"1.2.3.4", "80", "http", "http://1.2.3.4", "Test Page", "nginx", "Server: nginx", "China", "Beijing", "Beijing"},
	{"5.6.7.8", "443", "https", "https://5.6.7.8", "Secure Page", "Apache", "Server: Apache", "United States", "California", "Los Angeles"},
}

// localFofaResults targets loopback closed ports so active-mode port
// verification fails fast (connection refused) and deterministically, keeping
// the test hermetic instead of dialing real public IPs.
var localFofaResults = [][]string{
	{"127.0.0.1", "1", "http", "http://127.0.0.1:1", "Test Page", "nginx", "Server: nginx", "China", "Beijing", "Beijing"},
	{"127.0.0.1", "2", "https", "https://127.0.0.1:2", "Secure Page", "Apache", "Server: Apache", "United States", "California", "Los Angeles"},
}

// mockFofaServer creates a test server that simulates the FOFA API, returning
// the supplied rows from the search endpoint.
//
// The API-key adapter uses baseURL = ts.URL + "/api" and appends:
//   - "/v1/search/all" for searches
//   - "/v1/info/my"    for quota lookups
//
// Both endpoints are served so quota-aware callers (e.g. V2QueryService) see a
// healthy balance and proceed to search.
func mockFofaServer(results [][]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/v1/search/all", "/api":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   false,
				"size":    len(results),
				"results": results,
			})
		case "/api/v1/info/my":
			// Quota endpoint: report a positive balance so quota checks pass.
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"error":  false,
				"errmsg": "",
				"fcoin":  1000,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// newMockFofaRegistry builds an engine registry wired to a mock FOFA server.
func newMockFofaRegistry(serverURL string) *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	fofaAdapter := engine.NewFofaAdapter("test_key", "test@example.com")
	// Point the adapter at the mock server. The adapter appends "/v1/search/all".
	fofaAdapter.SetBaseURL(serverURL + "/api")
	registry.Register("fofa", fofaAdapter)
	return registry
}

// findAssetByIP returns the processed asset with the given IP, or nil.
func findAssetByIP(assets []*processor.ProcessedAsset, ip string) *processor.ProcessedAsset {
	for _, a := range assets {
		if a.IP == ip {
			return a
		}
	}
	return nil
}

func TestE2E_FullPipeline_PassiveMode(t *testing.T) {
	ts := mockFofaServer(defaultFofaResults)
	defer ts.Close()

	registry := newMockFofaRegistry(ts.URL)

	proc := processor.NewResultProcessor()
	exec := executor.NewExecutor(registry, proc)

	// Execute in passive mode (no verification, no annotation).
	resp, err := exec.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: []executor.EngineQuery{
			{Engine: "fofa", Query: `title="test"`},
		},
		Mode:      executor.ModePassive,
		MaxAssets: 10,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if len(resp.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", resp.Errors)
	}
	if len(resp.Assets) == 0 {
		t.Fatal("expected assets, got 0")
	}
	if len(resp.Assets) != 2 {
		t.Fatalf("expected 2 assets, got %d", len(resp.Assets))
	}

	// The processor dedups via map iteration + unstable sort, so result order is
	// not deterministic. Look assets up by IP instead of assuming an index.
	a := findAssetByIP(resp.Assets, "1.2.3.4")
	if a == nil {
		t.Fatalf("asset 1.2.3.4 not found in results: %+v", resp.Assets)
	}
	if a.Port != 80 {
		t.Errorf("asset[1.2.3.4].Port = %d, want 80", a.Port)
	}
	if a.Protocol != "http" {
		t.Errorf("asset[1.2.3.4].Protocol = %q, want http", a.Protocol)
	}

	b := findAssetByIP(resp.Assets, "5.6.7.8")
	if b == nil {
		t.Fatalf("asset 5.6.7.8 not found in results: %+v", resp.Assets)
	}
	if b.Port != 443 {
		t.Errorf("asset[5.6.7.8].Port = %d, want 443", b.Port)
	}

	// Verify engine stats.
	stats, ok := resp.EngineStats["fofa"]
	if !ok {
		t.Fatal("missing fofa engine stats")
	}
	if stats.TotalAssets != 2 {
		t.Errorf("fofa stats.TotalAssets = %d, want 2", stats.TotalAssets)
	}
	if stats.Error != "" {
		t.Errorf("fofa stats.Error = %q, want empty", stats.Error)
	}
}

func TestE2E_FullPipeline_ActiveMode(t *testing.T) {
	// Loopback closed-port assets: verification fails fast and deterministically.
	ts := mockFofaServer(localFofaResults)
	defer ts.Close()

	registry := newMockFofaRegistry(ts.URL)

	proc := processor.NewResultProcessor()
	exec := executor.NewExecutor(registry, proc)

	// Active mode includes port verification. The loopback ports above are closed,
	// so verification fails; that is expected and must not drop the assets.
	resp, err := exec.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: []executor.EngineQuery{
			{Engine: "fofa", Query: `title="test"`},
		},
		Mode:      executor.ModeActive,
		MaxAssets: 10,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(resp.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", resp.Errors)
	}
	if len(resp.Assets) == 0 {
		t.Fatal("expected assets even with failed verification")
	}
	if len(resp.Assets) != 2 {
		t.Fatalf("expected 2 assets, got %d", len(resp.Assets))
	}
}

func TestE2E_QueryService_WithMockEngine(t *testing.T) {
	ts := mockFofaServer(defaultFofaResults)
	defer ts.Close()

	registry := newMockFofaRegistry(ts.URL)

	svc := service.NewV2QueryService(registry)
	resp, err := svc.ExecuteNativeQuery(context.Background(), map[string]string{
		"fofa": `title="test"`,
	}, 10)
	if err != nil {
		t.Fatalf("ExecuteNativeQuery failed: %v", err)
	}
	if resp.TotalCount != 2 {
		t.Errorf("TotalCount = %d, want 2", resp.TotalCount)
	}
	if len(resp.Errors) > 0 {
		t.Errorf("unexpected errors: %v", resp.Errors)
	}
	if got := resp.EngineStats["fofa"]; got != 2 {
		t.Errorf("EngineStats[fofa] = %d, want 2", got)
	}
}
