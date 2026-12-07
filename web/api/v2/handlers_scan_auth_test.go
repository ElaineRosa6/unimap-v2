package v2

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/reachability"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
	"github.com/gorilla/mux"
)

func newScanRouter(t *testing.T, keyManager *auth.APIKeyManager) *mux.Router {
	t.Helper()
	handler := NewHandler(service.NewV2QueryService(engine.NewEngineRegistry()), authRouteServerInfo{})
	handler.SetVerifier(verifier.NewPortVerifier(verifier.WithOptions(verifier.Options{ConnectTimeout: 50 * time.Millisecond})))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, auth.NewAuthMiddleware(keyManager))
	return router
}

func generateKey(t *testing.T, keyManager *auth.APIKeyManager, permissions ...string) string {
	t.Helper()
	key, err := keyManager.GenerateAPIKey("scan auth test", permissions, time.Hour)
	if err != nil {
		t.Fatalf("failed to generate API key: %v", err)
	}
	return key.Key
}

// /verify 和 /reachability/check 都会向目标发主动流量，必须要求 api:scan；
// 只有 api:execute 的 key 不能再触发它们。
func TestActiveScanRoutesRequireScanPermission(t *testing.T) {
	keyManager := auth.NewAPIKeyManager("")
	t.Cleanup(keyManager.Stop)
	router := newScanRouter(t, keyManager)
	executeKey := generateKey(t, keyManager, string(auth.PermissionAPIExecute))
	scanKey := generateKey(t, keyManager, string(auth.PermissionAPIScan))

	cases := []struct {
		name string
		path string
		body string
	}{
		{"verify", "/api/v2/verify", `{"assets":[{"ip":"192.0.2.1","port":80}]}`},
		{"reachability", "/api/v2/reachability/check", `{"domains":["example.com"]}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name+" 拒绝 api:execute", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, testCase.path, strings.NewReader(testCase.body))
			req.Header.Set("X-API-Key", executeKey)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("期望 403，实际 %d：%s", rec.Code, rec.Body.String())
			}
		})
		t.Run(testCase.name+" 接受 api:scan", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, testCase.path, strings.NewReader(testCase.body))
			req.Header.Set("X-API-Key", scanKey)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
				t.Fatalf("持有 api:scan 不应被拒绝，实际 %d：%s", rec.Code, rec.Body.String())
			}
		})
	}
}

// 任务表是全局的：另一把 key 不能读或取消别人的异步任务。
func TestQueryTaskIsScopedToOwningAPIKey(t *testing.T) {
	keyManager := auth.NewAPIKeyManager("")
	t.Cleanup(keyManager.Stop)
	router := newScanRouter(t, keyManager)
	ownerKey := generateKey(t, keyManager, string(auth.PermissionAPIExecute))
	otherKey := generateKey(t, keyManager, string(auth.PermissionAPIExecute))

	create := httptest.NewRequest(http.MethodPost, "/api/v2/query/async", strings.NewReader(`{"queries":{"mock":"port=443"},"timeout_seconds":1}`))
	create.Header.Set("X-API-Key", ownerKey)
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, create)
	if createRec.Code != http.StatusAccepted {
		t.Fatalf("创建任务失败：%d %s", createRec.Code, createRec.Body.String())
	}
	location := createRec.Header().Get("Location")
	if location == "" {
		t.Fatal("缺少 Location 头")
	}

	read := func(key, method string) int {
		req := httptest.NewRequest(method, location, nil)
		req.Header.Set("X-API-Key", key)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := read(ownerKey, http.MethodGet); code != http.StatusOK {
		t.Fatalf("任务所有者应能读取，实际 %d", code)
	}
	if code := read(otherKey, http.MethodGet); code != http.StatusForbidden {
		t.Fatalf("其他 key 读取应被拒绝，实际 %d", code)
	}
	if code := read(otherKey, http.MethodDelete); code != http.StatusForbidden {
		t.Fatalf("其他 key 取消应被拒绝，实际 %d", code)
	}
	// 拒绝之后任务仍在运行，所有者仍能读到。
	if code := read(ownerKey, http.MethodGet); code != http.StatusOK {
		t.Fatalf("越权取消后任务不应消失，实际 %d", code)
	}
}

// 探测器没装配时，越限请求必须在取上限这一步之前就安全返回，而不是 panic。
func TestReachabilityCheckWithoutProberDoesNotPanic(t *testing.T) {
	handler := NewHandler(nil, nil)
	handler.reachProber = nil
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	domains := make([]string, 0, reachability.MaxDomains+1)
	for index := 0; index <= reachability.MaxDomains; index++ {
		domains = append(domains, `"host-`+strings.Repeat("a", 1)+`.example.com"`)
	}
	body := `{"domains":[` + strings.Join(domains, ",") + `]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v2/reachability/check", strings.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("期望 400（越限），实际 %d：%s", rec.Code, rec.Body.String())
	}
}

func TestPDToolsScopeBindingRejectsOutOfScopeOrPrivateTarget(t *testing.T) {
	handler := NewHandler(nil, nil)
	handler.SetPDTools(pdtools.NewManager(pdtools.ToolsConfig{
		Subfinder: pdtools.ToolConfig{Enabled: true, BinaryPath: "go"},
		Naabu:     pdtools.ToolConfig{Enabled: true, BinaryPath: "go"},
	}))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{"subfinder out-of-scope", "/api/v2/pdtools/subfinder", `{"domain":"evil.com","scope":["example.com"]}`},
		{"subfinder similar-suffix bypass", "/api/v2/pdtools/subfinder", `{"domain":"notexample.com","scope":["example.com"]}`},
		{"naabu private target", "/api/v2/pdtools/naabu", `{"target":"127.0.0.1","scope":["127.0.0.1"]}`},
		{"naabu supernet CIDR", "/api/v2/pdtools/naabu", `{"target":"8.8.8.8/0","scope":["8.8.8.8/0"]}`},
		{"naabu schemeless path bypass", "/api/v2/pdtools/naabu", `{"target":"127.0.0.1/admin","scope":["127.0.0.1/admin"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d: %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestPDToolsWildcardScopeMatchesAndValidationReturns400(t *testing.T) {
	handler := NewHandler(nil, nil)
	handler.SetPDTools(pdtools.NewManager(pdtools.ToolsConfig{
		Naabu: pdtools.ToolConfig{Enabled: true, BinaryPath: "go"},
	}))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	// Wildcard scope must match api.example.com and reach naabu's port validation (returns 400, not scope error).
	req := httptest.NewRequest(http.MethodPost, "/api/v2/pdtools/naabu", strings.NewReader(`{"target":"api.example.com","ports":"70000","scope":["*.example.com"]}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ports under wildcard scope, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "target_out_of_scope") {
		t.Fatalf("wildcard scope *.example.com should accept api.example.com, got %s", rec.Body.String())
	}
}

func TestSearchAndAsyncActiveQueriesRequireScanPermission(t *testing.T) {
	keyManager := auth.NewAPIKeyManager("")
	t.Cleanup(keyManager.Stop)
	router := newScanRouter(t, keyManager)
	executeKey := generateKey(t, keyManager, string(auth.PermissionAPIExecute))

	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{"search active", "/api/v2/search", `{"queries":[{"engine":"fofa","query":"port=80"}],"mode":"active"}`},
		{"search verify_alive", "/api/v2/search", `{"queries":[{"engine":"fofa","query":"port=80"}],"verify_alive":true}`},
		{"async aggressive", "/api/v2/query/async", `{"queries":{"fofa":"port=80"},"mode":"aggressive"}`},
		{"async verify_alive", "/api/v2/query/async", `{"queries":{"fofa":"port=80"},"verify_alive":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("X-API-Key", executeKey)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s expected 403 without api:scan, got %d (%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCanAccessTaskDeniesEmptyRequesterForOwnedTask(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v2/query/tasks/t1", nil)
	if canAccessTask(req, &service.QueryTask{ID: "t1", OwnerID: "owner-1"}) {
		t.Fatal("expected empty requester without API key ID to be denied for owned task")
	}
	if !canAccessTask(req, &service.QueryTask{ID: "t1", OwnerID: ""}) {
		t.Fatal("expected unowned task to be accessible when auth is disabled")
	}
}

func TestPDToolsScopeRejectsNonCanonicalIPsAndSchemelessUserinfo(t *testing.T) {
	handler := NewHandler(nil, nil)
	handler.SetPDTools(pdtools.NewManager(pdtools.ToolsConfig{
		Naabu: pdtools.ToolConfig{Enabled: true, BinaryPath: "go"},
	}))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	for _, payload := range []string{
		`{"target":"http://2130706433:8080","scope":["2130706433"]}`,
		`{"target":"http://0x7f000001:8080","scope":["0x7f000001"]}`,
		`{"target":"http://127.1:8080","scope":["127.1"]}`,
		`{"target":"allowed.com@127.0.0.1:8080","scope":["allowed.com@127.0.0.1"]}`,
		`{"target":"198.18.0.1","scope":["198.18.0.1"]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v2/pdtools/naabu", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for payload %s, got %d: %s", payload, rec.Code, rec.Body.String())
		}
	}
}
