package proxy

import (
	"testing"
)

func TestNewManager(t *testing.T) {
	config := Config{
		Enabled: true,
		HTTP:    "http://proxy:8080",
	}

	manager := NewManager(config)
	if manager == nil {
		t.Fatal("NewManager returned nil")
	}
}

func TestIsEnabled(t *testing.T) {
	tests := []struct {
		name     string
		config   Config
		expected bool
	}{
		{
			name: "enabled with http proxy",
			config: Config{
				Enabled: true,
				HTTP:    "http://proxy:8080",
			},
			expected: true,
		},
		{
			name: "enabled with socks5 proxy",
			config: Config{
				Enabled: true,
				SOCKS5:  "socks5://proxy:1080",
			},
			expected: true,
		},
		{
			name: "disabled",
			config: Config{
				Enabled: false,
				HTTP:    "http://proxy:8080",
			},
			expected: false,
		},
		{
			name: "enabled without proxy",
			config: Config{
				Enabled: true,
				HTTP:    "",
				SOCKS5:  "",
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := NewManager(tt.config)
			if manager.IsEnabled() != tt.expected {
				t.Errorf("Expected IsEnabled() to return %v", tt.expected)
			}
		})
	}
}

func TestGetProxyURL(t *testing.T) {
	tests := []struct {
		name     string
		config   Config
		expected string
	}{
		{
			name: "http proxy",
			config: Config{
				HTTP: "http://proxy:8080",
			},
			expected: "http://proxy:8080",
		},
		{
			name: "socks5 proxy",
			config: Config{
				SOCKS5: "socks5://proxy:1080",
			},
			expected: "socks5://proxy:1080",
		},
		{
			name: "http preferred over socks5",
			config: Config{
				HTTP:   "http://proxy:8080",
				SOCKS5: "socks5://proxy:1080",
			},
			expected: "http://proxy:8080",
		},
		{
			name: "no proxy",
			config: Config{
				HTTP:   "",
				SOCKS5: "",
			},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := NewManager(tt.config)
			result := manager.GetProxyURL()
			if result != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, result)
			}
		})
	}
}

func TestGetEngineProxy(t *testing.T) {
	config := Config{
		Enabled: true,
		HTTP:    "http://default:8080",
		Engines: map[string]string{
			"fofa":   "http://fofa-proxy:8080",
			"hunter": "http://hunter-proxy:8080",
		},
	}

	manager := NewManager(config)

	// 测试特定引擎代理
	proxy := manager.GetEngineProxy("fofa")
	if proxy != "http://fofa-proxy:8080" {
		t.Errorf("Expected 'http://fofa-proxy:8080', got '%s'", proxy)
	}

	// 测试默认代理
	proxy = manager.GetEngineProxy("unknown")
	if proxy != "http://default:8080" {
		t.Errorf("Expected 'http://default:8080', got '%s'", proxy)
	}
}

func TestGetPDToolProxy(t *testing.T) {
	config := Config{
		Enabled: true,
		HTTP:    "http://default:8080",
		PDTools: map[string]string{
			"subfinder": "http://subfinder-proxy:8080",
			"naabu":     "http://naabu-proxy:8080",
		},
	}

	manager := NewManager(config)

	// 测试特定工具代理
	proxy := manager.GetPDToolProxy("subfinder")
	if proxy != "http://subfinder-proxy:8080" {
		t.Errorf("Expected 'http://subfinder-proxy:8080', got '%s'", proxy)
	}

	// 测试默认代理
	proxy = manager.GetPDToolProxy("unknown")
	if proxy != "http://default:8080" {
		t.Errorf("Expected 'http://default:8080', got '%s'", proxy)
	}
}

func TestGetPDToolArgs(t *testing.T) {
	tests := []struct {
		name     string
		config   Config
		tool     string
		expected []string
	}{
		{
			name: "disabled",
			config: Config{
				Enabled: false,
			},
			tool:     "subfinder",
			expected: nil,
		},
		{
			name: "http proxy",
			config: Config{
				Enabled: true,
				HTTP:    "http://proxy:8080",
			},
			tool:     "subfinder",
			expected: []string{"-proxy", "http://proxy:8080"},
		},
		{
			name: "socks5 proxy",
			config: Config{
				Enabled: true,
				SOCKS5:  "socks5://proxy:1080",
			},
			tool:     "subfinder",
			expected: []string{"-proxy", "socks5://proxy:1080"},
		},
		{
			name: "tool specific proxy",
			config: Config{
				Enabled: true,
				HTTP:    "http://default:8080",
				PDTools: map[string]string{
					"subfinder": "http://subfinder-proxy:8080",
				},
			},
			tool:     "subfinder",
			expected: []string{"-proxy", "http://subfinder-proxy:8080"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := NewManager(tt.config)
			result := manager.GetPDToolArgs(tt.tool)

			if len(result) != len(tt.expected) {
				t.Errorf("Expected %d args, got %d", len(tt.expected), len(result))
				return
			}

			for i, arg := range result {
				if arg != tt.expected[i] {
					t.Errorf("Expected arg[%d] '%s', got '%s'", i, tt.expected[i], arg)
				}
			}
		})
	}
}

func TestUpdateConfig(t *testing.T) {
	config := Config{
		Enabled: false,
	}

	manager := NewManager(config)
	if manager.IsEnabled() {
		t.Error("Expected manager to be disabled")
	}

	newConfig := Config{
		Enabled: true,
		HTTP:    "http://proxy:8080",
	}

	manager.UpdateConfig(newConfig)
	if !manager.IsEnabled() {
		t.Error("Expected manager to be enabled after update")
	}
}

func TestGetProxyInfo(t *testing.T) {
	config := Config{
		Enabled: true,
		HTTP:    "http://proxy:8080",
		SOCKS5:  "socks5://proxy:1080",
		Engines: map[string]string{
			"fofa": "http://fofa-proxy:8080",
		},
		PDTools: map[string]string{
			"subfinder": "http://subfinder-proxy:8080",
		},
	}

	manager := NewManager(config)
	info := manager.GetProxyInfo()

	if info["enabled"] != true {
		t.Error("Expected enabled to be true")
	}
	if info["http"] != "http://proxy:8080" {
		t.Errorf("Expected http 'http://proxy:8080', got '%s'", info["http"])
	}
	if info["socks5"] != "socks5://proxy:1080" {
		t.Errorf("Expected socks5 'socks5://proxy:1080', got '%s'", info["socks5"])
	}
	if info["engines"] == nil {
		t.Error("Expected engines to be present")
	}
	if info["pdtools"] == nil {
		t.Error("Expected pdtools to be present")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		wantErr bool
	}{
		{
			name: "valid config",
			config: Config{
				Enabled: true,
				HTTP:    "http://proxy:8080",
			},
			wantErr: false,
		},
		{
			name: "disabled",
			config: Config{
				Enabled: false,
			},
			wantErr: false,
		},
		{
			name: "enabled without proxy",
			config: Config{
				Enabled: true,
				HTTP:    "",
				SOCKS5:  "",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := NewManager(tt.config)
			err := manager.Validate()

			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
