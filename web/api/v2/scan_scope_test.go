package v2

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 主动扫描必须带 scope：缺这一行就 400，默认是"谁都不打"。
// 单独测这个判定函数，是因为走到完整 handler 时会先撞 pdtools 依赖检查
// （503 tool_unavailable），掩盖掉参数校验的行为。
func TestRequireScanScopeRejectsEmpty(t *testing.T) {
	handler := &Handler{}
	for _, scope := range [][]string{nil, {}, {""}, {"   "}} {
		rec := httptest.NewRecorder()
		if handler.requireScanScope(rec, scope) {
			t.Fatalf("scope %#v must be rejected", scope)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("scope %#v: expected 400, got %d", scope, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, "missing_scope") {
			t.Fatalf("scope %#v: error code must be missing_scope, got %s", scope, body)
		}
	}
}

func TestRequireScanScopeAcceptsListedTarget(t *testing.T) {
	handler := &Handler{}
	rec := httptest.NewRecorder()
	if !handler.requireScanScope(rec, []string{"example.test"}) {
		t.Fatalf("a listed scope must be accepted: %s", rec.Body.String())
	}
}
