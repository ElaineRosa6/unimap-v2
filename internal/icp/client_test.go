package icp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewClient(t *testing.T) {
	config := Config{
		Enabled: true,
		APIURL:  "https://api.example.com/icp",
		APIKey:  "test_key",
		Timeout: 30,
	}

	client := NewClient(config)
	if client == nil {
		t.Fatal("NewClient returned nil")
	}
	if client.config.Enabled != true {
		t.Error("Expected Enabled to be true")
	}
	if client.config.APIURL != "https://api.example.com/icp" {
		t.Errorf("Expected APIURL 'https://api.example.com/icp', got '%s'", client.config.APIURL)
	}
}

func TestNewClientDefaultTimeout(t *testing.T) {
	config := Config{
		Enabled: true,
		APIURL:  "https://api.example.com/icp",
	}

	client := NewClient(config)
	if client.httpClient.Timeout != 30*1000000000 { // 30 seconds in nanoseconds
		t.Errorf("Expected default timeout 30s, got %v", client.httpClient.Timeout)
	}
}

func TestIsEnabled(t *testing.T) {
	tests := []struct {
		name     string
		config   Config
		expected bool
	}{
		{
			name: "enabled with url",
			config: Config{
				Enabled: true,
				APIURL:  "https://api.example.com/icp",
			},
			expected: true,
		},
		{
			name: "disabled",
			config: Config{
				Enabled: false,
				APIURL:  "https://api.example.com/icp",
			},
			expected: false,
		},
		{
			name: "enabled without url",
			config: Config{
				Enabled: true,
				APIURL:  "",
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(tt.config)
			if client.IsEnabled() != tt.expected {
				t.Errorf("Expected IsEnabled() to return %v", tt.expected)
			}
		})
	}
}

func TestQueryDisabled(t *testing.T) {
	config := Config{
		Enabled: false,
		APIURL:  "https://api.example.com/icp",
	}

	client := NewClient(config)
	ctx := context.Background()

	_, err := client.Query(ctx, "example.com")
	if err == nil {
		t.Error("Expected error for disabled client")
	}
}

func TestQuerySuccess(t *testing.T) {
	// 创建测试服务器
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 验证请求
		if r.Method != "GET" {
			t.Errorf("Expected GET method, got %s", r.Method)
		}

		domain := r.URL.Query().Get("domain")
		if domain != "example.com" {
			t.Errorf("Expected domain 'example.com', got '%s'", domain)
		}

		// 返回响应
		response := QueryResponse{
			Domain:      "example.com",
			ICPNumber:   "京ICP备12345678号",
			CompanyName: "Example Inc.",
			Status:      "active",
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	config := Config{
		Enabled: true,
		APIURL:  server.URL,
	}

	client := NewClient(config)
	ctx := context.Background()

	result, err := client.Query(ctx, "example.com")
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}

	if result.Domain != "example.com" {
		t.Errorf("Expected domain 'example.com', got '%s'", result.Domain)
	}
	if result.ICPNumber != "京ICP备12345678号" {
		t.Errorf("Expected ICPNumber '京ICP备12345678号', got '%s'", result.ICPNumber)
	}
}

func TestQueryWithAPIKey(t *testing.T) {
	// 创建测试服务器
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 验证认证头
		auth := r.Header.Get("Authorization")
		if auth != "Bearer test_api_key" {
			t.Errorf("Expected Authorization 'Bearer test_api_key', got '%s'", auth)
		}

		// 返回响应
		response := QueryResponse{
			Domain: "example.com",
			Status: "active",
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	config := Config{
		Enabled: true,
		APIURL:  server.URL,
		APIKey:  "test_api_key",
	}

	client := NewClient(config)
	ctx := context.Background()

	_, err := client.Query(ctx, "example.com")
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
}

func TestQueryServer(t *testing.T) {
	// 创建测试服务器
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	config := Config{
		Enabled: true,
		APIURL:  server.URL,
	}

	client := NewClient(config)
	ctx := context.Background()

	// 应该能够处理服务器错误
	_, err := client.Query(ctx, "example.com")
	// JSON 解析可能会失败，但不应该 panic
	if err != nil {
		t.Logf("Query returned error (expected): %v", err)
	}
}
