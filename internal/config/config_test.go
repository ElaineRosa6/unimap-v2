package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewManager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.yaml")
	mgr := NewManager(path)
	assert.NotNil(t, mgr)
	assert.Equal(t, path, mgr.path)
}

func TestResolveEnv(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))

	// Test $VAR format
	os.Setenv("TEST_VAR", "test_value")
	defer os.Unsetenv("TEST_VAR")

	result := mgr.ResolveEnv("$TEST_VAR")
	assert.Equal(t, "test_value", result)

	// Test ${VAR} format
	result = mgr.ResolveEnv("${TEST_VAR}")
	assert.Equal(t, "test_value", result)

	// Test non-existent env var
	result = mgr.ResolveEnv("$NON_EXISTENT")
	assert.Equal(t, "$NON_EXISTENT", result)

	// Test empty string
	result = mgr.ResolveEnv("")
	assert.Equal(t, "", result)

	// Test regular string
	result = mgr.ResolveEnv("regular_string")
	assert.Equal(t, "regular_string", result)
}

func TestApplyDefaults(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))
	var cfg Config

	mgr.applyDefaults(&cfg)

	// Test default engine configurations
	assert.Equal(t, "https://quake.360.net/api", cfg.Engines.Quake.BaseURL)
	assert.Equal(t, 5, cfg.Engines.Quake.QPS)
	assert.Equal(t, 30, cfg.Engines.Quake.Timeout)

	assert.Equal(t, "https://api.zoomeye.org", cfg.Engines.Zoomeye.BaseURL)
	assert.Equal(t, 3, cfg.Engines.Zoomeye.QPS)
	assert.Equal(t, 30, cfg.Engines.Zoomeye.Timeout)

	assert.Equal(t, "https://hunter.qianxin.com", cfg.Engines.Hunter.BaseURL)
	assert.Equal(t, 5, cfg.Engines.Hunter.QPS)
	assert.Equal(t, 30, cfg.Engines.Hunter.Timeout)

	assert.Equal(t, "https://fofa.info", cfg.Engines.Fofa.BaseURL)
	assert.Equal(t, "https://fofa.info", cfg.Engines.Fofa.WebURL)
	assert.Equal(t, 3, cfg.Engines.Fofa.QPS)
	assert.Equal(t, 30, cfg.Engines.Fofa.Timeout)

	assert.Equal(t, "https://api.shodan.io", cfg.Engines.Shodan.BaseURL)
	assert.Equal(t, 1, cfg.Engines.Shodan.QPS)
	assert.Equal(t, 30, cfg.Engines.Shodan.Timeout)


	assert.Equal(t, []string{"http://localhost:8449", "http://127.0.0.1:8449"}, cfg.Web.CORS.AllowedOrigins)
	assert.Equal(t, []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, cfg.Web.CORS.AllowedMethods)
	assert.Equal(t, []string{"Content-Type", "Authorization", "X-Requested-With", "X-WebSocket-Token"}, cfg.Web.CORS.AllowedHeaders)
	assert.Equal(t, 600, cfg.Web.CORS.MaxAge)

	assert.Equal(t, 60, cfg.Web.RateLimit.RequestsPerWindow)
	assert.Equal(t, 60, cfg.Web.RateLimit.WindowSeconds)

	assert.Equal(t, int64(10*1024*1024), cfg.Web.RequestLimits.MaxBodyBytes)
	assert.Equal(t, int64(10*1024*1024), cfg.Web.RequestLimits.MaxMultipartMemory)

}

func TestValidate(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))

	// Test valid configuration
	var validCfg Config
	mgr.applyDefaults(&validCfg)
	err := mgr.validate(&validCfg)
	assert.NoError(t, err)

	invalidCfg := validCfg
	// Test invalid configuration - quake QPS <= 0 (must be enabled first)
	invalidCfg = validCfg
	invalidCfg.Engines.Quake.Enabled = true
	invalidCfg.Engines.Quake.QPS = 0
	err = mgr.validate(&invalidCfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "quake engine qps must be greater than 0")
}

func TestLoadWithNonExistentFile(t *testing.T) {
	mgr := NewManager("non_existent_config.yaml")
	err := mgr.Load()

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read config file")
	assert.Nil(t, mgr.config.Load())
}


func TestResolveEnvWithComplexValues(t *testing.T) {
	mgr := NewManager(filepath.Join(t.TempDir(), "test.yaml"))

	// Set up test environment variables
	os.Setenv("API_KEY", "secret123")
	os.Setenv("DB_PASSWORD", "password456")
	defer os.Unsetenv("API_KEY")
	defer os.Unsetenv("DB_PASSWORD")

	// Test individual env vars (ResolveEnv only handles standalone env vars)
	testCases := []struct {
		input    string
		expected string
	}{
		{"${API_KEY}", "secret123"},
		{"$DB_PASSWORD", "password456"},
		{"regular_text", "regular_text"},
		{"${NON_EXISTENT}", "${NON_EXISTENT}"},
		{"$NON_EXISTENT", "$NON_EXISTENT"},
	}

	for _, tc := range testCases {
		result := mgr.ResolveEnv(tc.input)
		assert.Equal(t, tc.expected, result, "Failed for input: %s", tc.input)
	}
}

