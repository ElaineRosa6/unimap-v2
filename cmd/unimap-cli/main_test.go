package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cliContractAdapter struct{}

func (*cliContractAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "mock", Enabled: true}
}

func TestAPIKeyManagerSyncPersistsBootstrapKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api_keys.json")
	manager := auth.NewAPIKeyManager(path)
	key, err := manager.GenerateAPIKey("bootstrap", []string{"api:read"}, time.Hour)
	require.NoError(t, err)
	manager.Sync()
	manager.Stop()
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Greater(t, info.Size(), int64(0))

	reloaded := auth.NewAPIKeyManager(path)
	defer reloaded.Stop()
	assert.True(t, reloaded.CheckPermission(key.Key, "api:read"))
}
func (*cliContractAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "mock"}
}
func (*cliContractAdapter) Authenticate(context.Context) error { return nil }
func (*cliContractAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	return &engine.SearchResult{Assets: []*model.Asset{{IP: "192.0.2.10", Port: 443, Source: "mock"}}}, nil
}
func (*cliContractAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "mock"}, nil
}
func (*cliContractAdapter) IsAuthenticated() bool { return true }
func (*cliContractAdapter) SetProxy(string)       {}

func TestCLIUsesUnifiedQueryContract(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("mock", &cliContractAdapter{})
	response, err := executeQuery(context.Background(), registry, map[string]string{"mock": "port=443"}, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, response.TotalCount)
	assert.Equal(t, 1, response.EngineStats["mock"])
	require.Len(t, response.ProcessedAssets, 1)
	assert.Equal(t, "L0", response.ProcessedAssets[0].Reliability.String())
}

func TestLoadConfigReturnsErrorForMissingFile(t *testing.T) {
	cfg, err := loadConfig(filepath.Join(t.TempDir(), "missing.yaml"))
	require.Error(t, err)
	assert.Nil(t, cfg)
}
