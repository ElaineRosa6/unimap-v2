package docs

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestOpenAPIArtifactParsesAndCoversPublicSurfaces(t *testing.T) {
	var document struct {
		OpenAPI string                            `yaml:"openapi"`
		Paths   map[string]map[string]interface{} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(OpenAPI, &document); err != nil {
		t.Fatalf("parse embedded OpenAPI: %v", err)
	}
	if document.OpenAPI != "3.1.0" {
		t.Fatalf("unexpected OpenAPI version %q", document.OpenAPI)
	}
	for _, path := range []string{
		"/api/v2/query", "/api/v2/query/async", "/api/v2/query/tasks/{id}",
		"/api/v2/route/preview", "/api/v2/auth/{engine}/apikey",
		"/api/v2/pdtools/workflow", "/api/v2/reachability/check",
		"/api/v2/company/query",
		"/skill/v1/execute", "/mcp/v1/execute",
	} {
		if _, ok := document.Paths[path]; !ok {
			t.Errorf("OpenAPI is missing %s", path)
		}
	}
}
