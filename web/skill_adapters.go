package web

import (
	"context"
	"fmt"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

type queryServiceAdapter struct {
	svc *service.V2QueryService
}

func (a *queryServiceAdapter) ExecuteQuery(ctx context.Context, query string, engines []string, pageSize int) (interface{}, []string, map[string]int, error) {
	queries := make(map[string]string)
	for _, e := range engines {
		queries[e] = query
	}
	resp, err := a.svc.ExecuteNativeQuery(ctx, queries, pageSize)
	if err != nil {
		return nil, nil, nil, err
	}
	return resp.Assets, resp.Errors, resp.EngineStats, nil
}

func (a *queryServiceAdapter) ResolveEngines(engines []string) []string {
	available := a.svc.GetAvailableEngines()
	if len(engines) == 0 {
		return available
	}
	resolved := make([]string, 0, len(engines))
	for _, e := range engines {
		for _, a := range available {
			if e == a {
				resolved = append(resolved, e)
			}
		}
	}
	return resolved
}

type quotaManagerAdapter struct {
	registry *engine.EngineRegistry
}

func (a *quotaManagerAdapter) CheckQuota(engineName string) (bool, string) {
	adapter, err := a.registry.GetAdapter(engineName)
	if err != nil {
		return false, "engine not found"
	}
	if !adapter.IsAuthenticated() {
		return false, "engine not authenticated"
	}
	return true, ""
}

func (a *quotaManagerAdapter) ConsumeQuota(engineName string, amount int) error {
	return nil
}

func (a *quotaManagerAdapter) GetQuotaStatus(engineName string) (map[string]interface{}, error) {
	adapter, err := a.registry.GetAdapter(engineName)
	if err != nil {
		return nil, err
	}
	if !adapter.IsAuthenticated() {
		return map[string]interface{}{
			"engine":      engineName,
			"has_api_key": false,
		}, nil
	}
	quota, err := adapter.GetQuota(context.Background())
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"engine":            quota.Engine,
		"has_api_key":       quota.HasAPIKey,
		"api_key_balance":   quota.APIKeyBalance,
		"is_browser_logged": quota.IsBrowserLogged,
	}, nil
}

type engineRegistryAdapter struct {
	registry *engine.EngineRegistry
}

func (a *engineRegistryAdapter) ListAdapters() []string {
	return a.registry.ListAdapters()
}

func (a *engineRegistryAdapter) GetAdapter(name string) (interface{}, error) {
	adapter, err := a.registry.GetAdapter(name)
	if err != nil {
		return nil, fmt.Errorf("engine %s not found", name)
	}
	return adapter, nil
}
