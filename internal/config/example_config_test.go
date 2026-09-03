package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestExampleConfigFofaFieldsAreNestedUnderEngine(t *testing.T) {
	path := filepath.Join("..", "..", "configs", "config.yaml.example")
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	var cfg Config
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	assert.Equal(t, "${FOFA_EMAIL}", cfg.Engines.Fofa.Email)
	assert.Equal(t, "https://fofa.info", cfg.Engines.Fofa.BaseURL)
	assert.Equal(t, 3, cfg.Engines.Fofa.QPS)
	assert.Equal(t, 30, cfg.Engines.Fofa.Timeout)
}
