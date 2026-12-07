package executor_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bodyBannerStubAdapter struct {
	result *engine.SearchResult
}

func (a *bodyBannerStubAdapter) Meta() engine.EngineMeta {
	return engine.EngineMeta{Name: "stub", Enabled: true}
}

func (a *bodyBannerStubAdapter) Capabilities() engine.EngineCapabilities {
	return engine.EngineCapabilities{Name: "stub"}
}

func (a *bodyBannerStubAdapter) Authenticate(context.Context) error { return nil }

func (a *bodyBannerStubAdapter) Search(context.Context, string, engine.SearchOptions) (*engine.SearchResult, error) {
	return a.result, nil
}

func (a *bodyBannerStubAdapter) GetQuota(context.Context) (*engine.QuotaStatus, error) {
	return &engine.QuotaStatus{Engine: "stub"}, nil
}

func (a *bodyBannerStubAdapter) IsAuthenticated() bool { return true }
func (a *bodyBannerStubAdapter) SetProxy(string)       {}

// 正文与 Banner 必须从适配器一路穿到 query_assets 的资产对象：正文留在
// extra.body，Banner 映射到 body_snippet。只在其中一个映射点做单测会漏掉
// executor 这一跳。
func TestExecutorCarriesBodyAndBannerIntoQueryAssetFields(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("stub", &bodyBannerStubAdapter{result: &engine.SearchResult{
		Assets: []*model.Asset{{
			IP: "192.0.2.10", Port: 443, Protocol: "https", Host: "example.com",
			Banner: "HTTP/1.1 200 OK\r\nServer: nginx",
			Extra:  map[string]interface{}{"body": "<html><title>Login</title></html>"},
		}},
		Pagination: engine.Pagination{Page: 1, PageSize: 50, UpstreamTotal: 1, UpstreamTotalKnown: true},
	}})
	exec := executor.NewExecutor(registry, processor.NewResultProcessor())

	resp, err := exec.Execute(context.Background(), &executor.ExecuteRequest{
		Queries: []executor.EngineQuery{{Engine: "stub", Query: `title="Login"`}},
		Mode:    executor.ModePassive,
	})
	require.NoError(t, err)
	require.Len(t, resp.Assets, 1)

	asset := resp.Assets[0]
	assert.Equal(t, "<html><title>Login</title></html>", asset.Extra["body"])
	assert.Equal(t, "HTTP/1.1 200 OK\r\nServer: nginx", asset.BodySnippet)

	encoded, err := json.Marshal(asset)
	require.NoError(t, err)
	var decoded map[string]interface{}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.Equal(t, "HTTP/1.1 200 OK\r\nServer: nginx", decoded["body_snippet"])
	extra, ok := decoded["extra"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "<html><title>Login</title></html>", extra["body"])
}
