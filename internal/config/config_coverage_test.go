package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

// --- cookies.go tests ---

func TestGetConfig_Nil(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	cfg := mgr.GetConfig()
	assert.Nil(t, cfg)
}

func TestGetConfig_NonNil(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)
	mgr.config.Store(&cfg)

	got := mgr.GetConfig()
	assert.NotNil(t, got)
	assert.Equal(t, 8449, got.Web.Port)
}

// --- Load with valid file ---

func TestLoad_WithValidFile(t *testing.T) {
	tmpDir := t.TempDir()
	tmpPath := filepath.Join(tmpDir, "config.yaml")

	// Create a minimal config file with env var substitution
	os.Setenv("TEST_API_KEY", "testkey123")
	defer os.Unsetenv("TEST_API_KEY")

	content := `
web:
  port: 9001
`
	err := os.WriteFile(tmpPath, []byte(content), 0644)
	assert.NoError(t, err)

	mgr := NewManager(tmpPath)
	err = mgr.Load()
	assert.NoError(t, err)
	assert.NotNil(t, mgr.config.Load())
	assert.Equal(t, 9001, mgr.GetConfig().Web.Port)
}

func TestLoad_WithEnvVars(t *testing.T) {
	tmpDir := t.TempDir()
	tmpPath := filepath.Join(tmpDir, "config_env.yaml")

	os.Setenv("UNIMAP_LOG_LEVEL", "debug")
	defer os.Unsetenv("UNIMAP_LOG_LEVEL")

	// Use string field that will be resolved
	content := `
web:
  auth:
    api_key_store: "${UNIMAP_LOG_LEVEL}"
`
	err := os.WriteFile(tmpPath, []byte(content), 0644)
	assert.NoError(t, err)

	mgr := NewManager(tmpPath)
	err = mgr.Load()
	assert.NoError(t, err)
	assert.Equal(t, "debug", mgr.GetConfig().Web.Auth.APIKeyStore)
}

// --- validate edge cases ---

func TestValidate_WebRateLimit(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)

	// Invalid: requests per window <= 0
	cfg.Web.RateLimit.RequestsPerWindow = 0
	err := mgr.validate(&cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "requests_per_window")
}

func TestValidate_WebRateLimit_Window(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)

	cfg.Web.RateLimit.WindowSeconds = 0
	err := mgr.validate(&cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "window_seconds")
}

func TestValidate_RequestMaxBodyBytes(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)

	cfg.Web.RequestLimits.MaxBodyBytes = -1
	err := mgr.validate(&cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "max_body_bytes")
}

func TestValidate_FofaEnabled(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)

	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = ""
	cfg.Engines.Fofa.Email = ""
	cfg.Engines.Fofa.UseWebAPI = false
	err := mgr.validate(&cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "api_key")
}

func TestValidate_ThirdPartyFofaDoesNotRequireEmail(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)

	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.Engines.Fofa.Email = ""
	cfg.Engines.Fofa.BaseURL = "https://fafaapi.info"
	cfg.Engines.Fofa.UseWebAPI = false
	assert.NoError(t, mgr.validate(&cfg))
}

func TestValidate_OfficialFofaRequiresEmail(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	mgr.applyDefaults(&cfg)

	cfg.Engines.Fofa.Enabled = true
	cfg.Engines.Fofa.APIKey = "test-key"
	cfg.Engines.Fofa.Email = ""
	cfg.Engines.Fofa.BaseURL = "https://fofa.info"
	cfg.Engines.Fofa.UseWebAPI = false
	err := mgr.validate(&cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "requires email")
}

func TestApplyDefaults_NonZeroPreserved(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config
	cfg.Web.Port = 9001 // non-zero, should be preserved
	mgr.applyDefaults(&cfg)

	assert.Equal(t, 9001, cfg.Web.Port)
}
