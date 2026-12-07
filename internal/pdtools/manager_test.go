package pdtools

import (
	"context"
	"testing"
)

func TestNewManager(t *testing.T) {
	config := ToolsConfig{
		Subfinder: ToolConfig{
			Enabled:    true,
			BinaryPath: "subfinder",
			Timeout:    30,
		},
	}

	manager := NewManager(config)
	if manager == nil {
		t.Fatal("NewManager returned nil")
	}
}

func TestSetProxy(t *testing.T) {
	config := ToolsConfig{}
	manager := NewManager(config)

	manager.SetProxy("http://proxy:8080")
	if len(manager.proxyArgs) != 2 {
		t.Errorf("Expected 2 proxy args, got %d", len(manager.proxyArgs))
	}
	if manager.proxyArgs[0] != "-proxy" {
		t.Errorf("Expected first arg '-proxy', got '%s'", manager.proxyArgs[0])
	}
	if manager.proxyArgs[1] != "http://proxy:8080" {
		t.Errorf("Expected second arg 'http://proxy:8080', got '%s'", manager.proxyArgs[1])
	}
}

func TestSetProxyEmpty(t *testing.T) {
	config := ToolsConfig{}
	manager := NewManager(config)

	manager.SetProxy("")
	if len(manager.proxyArgs) != 0 {
		t.Errorf("Expected 0 proxy args, got %d", len(manager.proxyArgs))
	}
}

func TestIsToolAvailable(t *testing.T) {
	config := ToolsConfig{
		Subfinder: ToolConfig{
			Enabled:    true,
			BinaryPath: "nonexistent_tool",
		},
		Naabu: ToolConfig{
			Enabled:    false,
			BinaryPath: "naabu",
		},
	}

	manager := NewManager(config)

	// 测试不存在的工具
	if manager.IsToolAvailable(ToolSubfinder) {
		t.Error("Expected subfinder to be unavailable")
	}

	// 测试禁用的工具
	if manager.IsToolAvailable(ToolNaabu) {
		t.Error("Expected naabu to be unavailable")
	}

	// 测试未配置的工具
	if manager.IsToolAvailable(ToolHttpx) {
		t.Error("Expected httpx to be unavailable")
	}
}

func TestGetToolConfig(t *testing.T) {
	config := ToolsConfig{
		Subfinder: ToolConfig{
			Enabled:    true,
			BinaryPath: "subfinder",
			Timeout:    30,
		},
		Httpx: ToolConfig{
			Enabled:    false,
			BinaryPath: "httpx",
		},
	}

	manager := NewManager(config)

	// 测试存在的工具
	cfg := manager.getToolConfig(ToolSubfinder)
	if cfg == nil {
		t.Fatal("Expected config for subfinder")
	}
	if !cfg.Enabled {
		t.Error("Expected subfinder to be enabled")
	}
	if cfg.BinaryPath != "subfinder" {
		t.Errorf("Expected BinaryPath 'subfinder', got '%s'", cfg.BinaryPath)
	}

	// 测试存在的工具（但禁用）
	cfg = manager.getToolConfig(ToolHttpx)
	if cfg == nil {
		t.Fatal("Expected config for httpx")
	}
	if cfg.Enabled {
		t.Error("Expected httpx to be disabled")
	}

	// 测试未配置的工具（返回零值配置）
	cfg = manager.getToolConfig(ToolNuclei)
	if cfg == nil {
		t.Fatal("Expected config for nuclei")
	}
	if cfg.Enabled {
		t.Error("Expected nuclei to be disabled")
	}
	if cfg.BinaryPath != "" {
		t.Errorf("Expected empty BinaryPath for nuclei, got '%s'", cfg.BinaryPath)
	}
}

func TestGetAvailableTools(t *testing.T) {
	config := ToolsConfig{
		Subfinder: ToolConfig{
			Enabled:    true,
			BinaryPath: "nonexistent_tool",
		},
		Naabu: ToolConfig{
			Enabled:    false,
			BinaryPath: "naabu",
		},
	}

	manager := NewManager(config)
	tools := manager.GetAvailableTools()

	// 没有工具应该可用
	if len(tools) != 0 {
		t.Errorf("Expected 0 available tools, got %d", len(tools))
	}
}

func TestParseOutputLines(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected int
	}{
		{
			name:     "empty input",
			input:    "",
			expected: 0,
		},
		{
			name:     "single line",
			input:    "example.com",
			expected: 1,
		},
		{
			name:     "multiple lines",
			input:    "example.com\ntest.com\ndemo.com",
			expected: 3,
		},
		{
			name:     "with empty lines",
			input:    "example.com\n\ntest.com\n",
			expected: 2,
		},
		{
			name:     "with bracket lines",
			input:    "[INF] Loading\nexample.com\n[INF] Done",
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseOutputLines(tt.input)
			if len(result) != tt.expected {
				t.Errorf("Expected %d lines, got %d", tt.expected, len(result))
			}
		})
	}
}

func TestRunCLI(t *testing.T) {
	config := ToolsConfig{
		Subfinder: ToolConfig{
			Enabled:    false,
			BinaryPath: "subfinder",
			Timeout:    30,
		},
	}

	manager := NewManager(config)
	ctx := context.Background()

	// 测试禁用的工具
	_, err := manager.runCLI(ctx, "subfinder", []string{"-d", "example.com"})
	if err == nil {
		t.Error("Expected error for disabled tool")
	}
}

func TestRunCLIWithStdin(t *testing.T) {
	config := ToolsConfig{
		Nuclei: ToolConfig{
			Enabled:    false,
			BinaryPath: "nuclei",
			Timeout:    30,
		},
	}

	manager := NewManager(config)
	ctx := context.Background()

	// 测试禁用的工具
	_, err := manager.runCLIWithStdin(ctx, "nuclei", []string{"-silent"}, "example.com")
	if err == nil {
		t.Error("Expected error for disabled tool")
	}
}
