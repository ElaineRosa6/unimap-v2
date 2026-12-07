package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"gopkg.in/yaml.v3"
)

// 文档与路由必须一一对上。这条测试是给"忘记同步 openapi.yaml"和"删了路由
// 但文档还留着"两个方向兜底的：前者让调用方按文档打 404，后者让文档谎报能力。
func TestOpenAPIPathsMatchRegisteredRoutes(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Web.Auth.APIKeyStore = filepath.Join(dir, "api_keys.json")
	cfg.Web.Auth.CredentialStore = filepath.Join(dir, "credentials.enc")
	cfg.Web.Auth.CredentialKeyFile = filepath.Join(dir, "credentials.key")
	server, err := NewServer(8449, cfg)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer func() { _ = server.Shutdown(context.Background()) }()
	server.apiAuth = nil

	router := NewRouter(server)
	_ = router.RegisterRoutes()

	registered := append(router.V2Patterns(), router.StaticPatterns()...)
	documented := parseOpenAPIPaths(t)

	// 方向一：文档里写的每个 path 都必须真能命中。
	for path := range documented {
		if !isRegistered(path, registered) {
			t.Errorf("openapi.yaml documents %s but no route serves it", path)
		}
	}
	// 方向二：注册过的每个 v2 path 都必须写进文档（主 mux 的挂载点用前缀，单独判）。
	for _, pattern := range router.V2Patterns() {
		if _, ok := documented[pattern]; !ok {
			t.Errorf("route %s is registered but missing from openapi.yaml", pattern)
		}
	}
}

func TestStaticMountsAreDocumented(t *testing.T) {
	documented := parseOpenAPIPaths(t)
	for _, mount := range []string{"/health", "/mcp", "/skill/v1/tools", "/mcp/v1/tools"} {
		if _, ok := documented[mount]; !ok {
			t.Errorf("openapi.yaml is missing %s", mount)
		}
	}
}

func parseOpenAPIPaths(t *testing.T) map[string]struct{} {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "docs", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read openapi.yaml: %v", err)
	}
	var document struct {
		Paths map[string]map[string]interface{} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("parse openapi.yaml: %v", err)
	}
	out := make(map[string]struct{}, len(document.Paths))
	for path := range document.Paths {
		out[path] = struct{}{}
	}
	return out
}

// isRegistered 判一个文档路径有没有被某个注册点服务到。
// 主 mux 用的是前缀挂载（/skill/v1/、/mcp/v1/），所以要按前缀判，不能只比等号。
func isRegistered(path string, patterns []string) bool {
	for _, pattern := range patterns {
		if path == pattern {
			return true
		}
		if strings.HasSuffix(pattern, "/") && strings.HasPrefix(path, pattern) {
			return true
		}
	}
	return false
}
