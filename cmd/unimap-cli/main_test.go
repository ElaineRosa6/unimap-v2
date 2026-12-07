package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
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
	// 顺手把 system.max_concurrent 走通：CLI 的直接查询路径同样要按配置设上限。
	cfg := &config.Config{}
	cfg.System.MaxConcurrent = 1
	response, err := executeQuery(context.Background(), cfg, registry, map[string]string{"mock": "port=443"}, 10)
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

// doctor 的第一职责是"缺什么说清楚"，所以配置读不到也不能直接退出：报告里要有
// 一条 error 加一条"怎么补"。
func TestDoctorReportExplainsAMissingConfigFile(t *testing.T) {
	report := doctorReport(filepath.Join(t.TempDir(), "missing.yaml"))

	assert.False(t, report.Ready)
	require.Contains(t, report.NotReady, selfcheck.ItemServiceConfig)

	configItem := doctorItem(t, report, selfcheck.ItemServiceConfig)
	assert.Equal(t, health.StateError, configItem.State)
	assert.NotEmpty(t, configItem.Fix)
	assert.Contains(t, selfcheck.RenderText(report), "怎么补：")
}

// 空配置是自检必须能解释的状态：什么都没配，报告要说清缺引擎与凭据，同时仍然
// 列出这个部署已经注册的技能（列表按服务端同一处装配取）。
func TestDoctorReportOnAnEmptyConfigAsksForEnginesAndCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))

	report := doctorReport(path)

	assert.False(t, report.Ready)
	assert.Contains(t, report.NotReady, selfcheck.ItemServiceEngines)
	assert.Contains(t, report.NotReady, selfcheck.ItemServiceCredentials)

	skills := doctorItem(t, report, selfcheck.ItemServiceSkills)
	assert.Equal(t, health.StateReady, skills.State)
	assert.Contains(t, skills.Detail, "self_check")
}

func doctorItem(t *testing.T, report selfcheck.Report, name string) selfcheck.Item {
	t.Helper()
	for _, item := range report.Items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("report has no item %q", name)
	return selfcheck.Item{}
}
