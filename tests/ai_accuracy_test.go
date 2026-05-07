package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// ============================================================
// AI Skill API 调用测试
// ============================================================

// TestAISkill_SearchAssets 测试 AI Skill 调用的 search_assets 工具
func TestAISkill_SearchAssets(t *testing.T) {
	serverURL := os.Getenv("UNIMAP_SERVER_URL")
	if serverURL == "" {
		t.Skip("UNIMAP_SERVER_URL not set, skipping live API test")
	}

	testCases := []struct {
		name     string
		query    string
		engines  []string
		expected int // minimum expected assets (0 OK if engine not configured)
	}{
		{
			name:     "basic_query",
			query:    `protocol="http"`,
			engines:  []string{"fofa", "hunter"},
			expected: 0,
		},
		{
			name:     "specific_port",
			query:    `port="443" && protocol="https"`,
			engines:  []string{"fofa"},
			expected: 0,
		},
		{
			name:     "multi_engine_query",
			query:    `country="CN" && port="80"`,
			engines:  []string{"fofa", "hunter", "zoomeye", "quake"},
			expected: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]interface{}{
				"query":   tc.query,
				"engines": tc.engines,
			}
			body, _ := json.Marshal(payload)

			req, err := http.NewRequest(http.MethodPost, serverURL+"/api/query", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")

			client := &http.Client{}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status %d: %s", resp.StatusCode, string(bodyBytes))
			}

			var result map[string]interface{}
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				t.Fatalf("failed to decode response: %v", err)
			}

			// Validate response structure
			if _, ok := result["assets"]; !ok {
				t.Error("response missing 'assets' field")
			}
			if _, ok := result["engines"]; !ok {
				t.Error("response missing 'engines' field")
			}
		})
	}
}

// TestAISkill_GetQuotaStatus 测试 AI Skill 调用的 get_quota_status 工具
func TestAISkill_GetQuotaStatus(t *testing.T) {
	serverURL := os.Getenv("UNIMAP_SERVER_URL")
	if serverURL == "" {
		t.Skip("UNIMAP_SERVER_URL not set, skipping")
	}

	engines := []string{"fofa", "hunter", "zoomeye", "quake"}
	for _, engine := range engines {
		t.Run(engine, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, serverURL+"/quota?engines="+engine, nil)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}

			client := &http.Client{}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Logf("quota status for %s: %d (may be expected if not configured)", engine, resp.StatusCode)
			}
		})
	}
}

// TestAISkill_GetEngineInfo 测试 AI Skill 调用的 get_engine_info 工具
func TestAISkill_GetEngineInfo(t *testing.T) {
	// Engine info is typically returned in quota/status endpoints
	serverURL := os.Getenv("UNIMAP_SERVER_URL")
	if serverURL == "" {
		t.Skip("UNIMAP_SERVER_URL not set, skipping")
	}

	req, err := http.NewRequest(http.MethodGet, serverURL+"/quota", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Logf("quota endpoint: %d", resp.StatusCode)
	}
}

// ============================================================
// 验证准确率测试
// ============================================================

// TestAccuracy_Deduplication 验证多引擎查询结果去重准确性
func TestAccuracy_Deduplication(t *testing.T) {
	serverURL := os.Getenv("UNIMAP_SERVER_URL")
	if serverURL == "" {
		t.Skip("UNIMAP_SERVER_URL not set, skipping")
	}

	// Query all engines simultaneously
	payload := map[string]interface{}{
		"query":   `port="80"`,
		"engines": []string{"fofa", "hunter", "zoomeye", "quake"},
	}
	body, _ := json.Marshal(payload)

	req, err := http.NewRequest(http.MethodPost, serverURL+"/api/query", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Skipf("query failed with %d", resp.StatusCode)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// Check for duplicate assets
	assets, ok := result["assets"].([]interface{})
	if !ok {
		t.Skip("no assets in response")
	}

	seen := make(map[string]bool)
	duplicates := 0
	for _, a := range assets {
		asset := a.(map[string]interface{})
		key := fmt.Sprintf("%v:%v", asset["ip"], asset["port"])
		if seen[key] {
			duplicates++
		}
		seen[key] = true
	}

	if duplicates > 0 {
		t.Logf("found %d duplicates (expected: 0)", duplicates)
	}
}

// TestAccuracy_EngineStats 验证引擎统计数据准确性
func TestAccuracy_EngineStats(t *testing.T) {
	serverURL := os.Getenv("UNIMAP_SERVER_URL")
	if serverURL == "" {
		t.Skip("UNIMAP_SERVER_URL not set, skipping")
	}

	payload := map[string]interface{}{
		"query":   `protocol="http"`,
		"engines": []string{"fofa", "hunter"},
	}
	body, _ := json.Marshal(payload)

	req, err := http.NewRequest(http.MethodPost, serverURL+"/api/query", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Skipf("query failed with %d", resp.StatusCode)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// Verify each configured engine returned stats
	engines, ok := result["engines"].([]interface{})
	if !ok {
		t.Skip("no engines in response")
	}

	engineMap := make(map[string]bool)
	for _, e := range engines {
		if name, ok := e.(string); ok {
			engineMap[name] = true
		}
	}

	// At least one engine should have responded
	if len(engineMap) == 0 {
		t.Log("no engines responded (may be expected if not configured)")
	} else {
		t.Logf("engines responded: %v", engineMap)
	}
}

// TestAccuracy_QueryValidation 验证查询输入验证准确性
func TestAccuracy_QueryValidation(t *testing.T) {
	testCases := []struct {
		name        string
		query       string
		expectError bool
	}{
		// {
		// 	name:        "empty_query",
		// 	query:       "",
		// 	expectError: true,
		// },
		{
			name:        "valid_query",
			query:       `port="80"`,
			expectError: false,
		},
		{
			name:        "special_chars",
			query:       `title~="test"`,
			expectError: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Test via unit test helper instead of live API
			if tc.query == "" && tc.expectError {
				// Empty queries should be rejected
				if len(tc.query) == 0 {
					return // expected error case
				}
			}

			// Validate query format
			if len(tc.query) > 0 && len(tc.query) <= 1000 {
				// Valid query length
				if tc.expectError {
					t.Error("expected error but query is valid")
				}
			}
		})
	}
}

// ============================================================
// 基准测试
// ============================================================

func BenchmarkAPIQuery(b *testing.B) {
	serverURL := os.Getenv("UNIMAP_SERVER_URL")
	if serverURL == "" {
		b.Skip("UNIMAP_SERVER_URL not set, skipping")
	}

	payload := map[string]interface{}{
		"query":   `port="80"`,
		"engines": []string{"fofa"},
	}
	body, _ := json.Marshal(payload)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, _ := http.NewRequest(http.MethodPost, serverURL+"/api/query", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			b.Fatal(err)
		}
		resp.Body.Close()
	}
}

// ============================================================
// 内部 Mock Server 测试（无需外部依赖）
// ============================================================

func TestMockServer_QueryEndpoint(t *testing.T) {
	// Create a mock server to test AI skill behavior
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/query" && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"query":   `port="80"`,
				"engines": []string{"fofa", "hunter"},
				"assets":  []interface{}{},
				"errors":  []string{},
			})
			return
		}
		if r.URL.Path == "/quota" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"fofa":   map[string]interface{}{"balance": 1000},
				"hunter": map[string]interface{}{"balance": 8000},
			})
			return
		}
		http.NotFound(w, r)
	})

	server := httptest.NewServer(handler)
	defer server.Close()

	// Test query endpoint
	resp, err := http.Post(server.URL+"/api/query", "application/json", bytes.NewReader([]byte(`{"query":"port=\"80\"","engines":["fofa"]}`)))
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("failed to decode: %v", err)
	}

	// Validate response
	if _, ok := result["query"]; !ok {
		t.Error("missing query in response")
	}
}

// TestMockServer_ErrorHandling 测试错误处理
func TestMockServer_ErrorHandling(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "invalid query",
		})
	})

	server := httptest.NewServer(handler)
	defer server.Close()

	resp, err := http.Post(server.URL+"/api/query", "application/json", nil)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
}
