package skill_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngineSkillReturnsTypedAdapterMetadata(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))

	result, err := skill.NewEngineSkill(registry).Execute(context.Background(), map[string]interface{}{"engine": "fofa"})
	require.NoError(t, err)
	info, ok := result.(map[string]interface{})
	require.True(t, ok)

	assert.Equal(t, "fofa", info["name"])
	assert.Equal(t, engine.EngineTypeBoth, info["type"])
	assert.Equal(t, engine.AuthMethodAPIKey, info["auth_method"])
	assert.NotEmpty(t, info["query_syntax"])
	assert.Equal(t, true, info["enabled"])
	rateLimit, ok := info["rate_limit"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, 5, rateLimit["qps"])
}

type queryServiceSpy struct {
	legacyCalls  int
	nativeCalls  int
	nativeQuery  map[string]string
	resolved     []string
	legacyQuery  string
	legacyEngine []string
}

func (s *queryServiceSpy) ExecuteQuery(_ context.Context, query string, engines []string, _ int) (interface{}, []string, map[string]int, error) {
	s.legacyCalls++
	s.legacyQuery = query
	s.legacyEngine = append([]string(nil), engines...)
	return []interface{}{"legacy-asset"}, nil, map[string]int{"legacy": 1}, nil
}

func (s *queryServiceSpy) ExecuteNativeQuery(_ context.Context, queries map[string]string, _ int) (interface{}, []string, map[string]int, error) {
	s.nativeCalls++
	s.nativeQuery = make(map[string]string, len(queries))
	for name, query := range queries {
		s.nativeQuery[name] = query
	}
	return []interface{}{"native-asset"}, nil, map[string]int{"fofa": 1, "hunter": 1}, nil
}

func (s *queryServiceSpy) ResolveEngines(engines []string) []string {
	if len(engines) > 0 {
		return append([]string(nil), engines...)
	}
	return append([]string(nil), s.resolved...)
}

type quotaSpy struct {
	checked []string
}

func (s *quotaSpy) CheckQuota(engineName string) (bool, string) {
	s.checked = append(s.checked, engineName)
	return true, ""
}

func (s *quotaSpy) GetQuotaStatus(string) (map[string]interface{}, error) {
	return map[string]interface{}{}, nil
}

func TestQuerySkillNativeQueriesAreAuthoritative(t *testing.T) {
	queryService := &queryServiceSpy{}
	quota := &quotaSpy{}
	querySkill := skill.NewQuerySkill(queryService, quota)

	result, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"query":   "legacy query must not be used",
		"engines": []string{"legacy"},
		"queries": map[string]interface{}{
			"hunter": "web.title=TARGET",
			"fofa":   "title=TARGET",
		},
		"max_assets": 7,
	})
	require.NoError(t, err)

	assert.Equal(t, 0, queryService.legacyCalls)
	assert.Equal(t, 1, queryService.nativeCalls)
	assert.Equal(t, map[string]string{
		"fofa":   "title=TARGET",
		"hunter": "web.title=TARGET",
	}, queryService.nativeQuery)
	assert.Equal(t, []string{"fofa", "hunter"}, quota.checked, "quota checks must be deterministic")
	assert.Equal(t, 1, result.(map[string]interface{})["total"])
}

func TestQuerySkillLegacyQueryAndMissingContract(t *testing.T) {
	queryService := &queryServiceSpy{resolved: []string{"mock"}}
	querySkill := skill.NewQuerySkill(queryService, nil)

	_, err := querySkill.Execute(context.Background(), map[string]interface{}{"query": "port=443"})
	require.NoError(t, err)
	assert.Equal(t, 1, queryService.legacyCalls)
	assert.Equal(t, "port=443", queryService.legacyQuery)
	assert.Equal(t, []string{"mock"}, queryService.legacyEngine)

	_, err = querySkill.Execute(context.Background(), map[string]interface{}{
		"query":   "title=login",
		"queries": map[string]interface{}{},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, queryService.legacyCalls, "an empty native map falls back to the legacy query")
	assert.Equal(t, "title=login", queryService.legacyQuery)

	_, err = querySkill.Execute(context.Background(), map[string]interface{}{
		"queries": map[string]interface{}{},
	})
	require.Error(t, err)
	assert.Equal(t, "MISSING_PARAMETER", err.(*skill.SkillError).Code)

	_, err = querySkill.Execute(context.Background(), map[string]interface{}{})
	require.Error(t, err)
	assert.Equal(t, "MISSING_PARAMETER", err.(*skill.SkillError).Code)
}

type registryTestSkill struct {
	name    string
	enabled bool
}

func (s registryTestSkill) Name() string        { return s.name }
func (s registryTestSkill) Description() string { return s.name }
func (s registryTestSkill) Version() string     { return "test" }
func (s registryTestSkill) Execute(context.Context, map[string]interface{}) (interface{}, error) {
	return nil, nil
}
func (s registryTestSkill) GetSchema() skill.SkillSchema { return skill.SkillSchema{Name: s.name} }
func (s registryTestSkill) IsEnabled() bool              { return s.enabled }

func TestSkillRegistryAndDescriptorAreDeterministic(t *testing.T) {
	registry := skill.NewSkillRegistry()
	registry.Register(registryTestSkill{name: "zeta", enabled: true})
	registry.Register(registryTestSkill{name: "alpha", enabled: true})
	registry.Register(registryTestSkill{name: "beta", enabled: false})

	assert.Equal(t, []string{"alpha", "beta", "zeta"}, registry.List())
	enabled := registry.ListEnabled()
	require.Len(t, enabled, 2)
	assert.Equal(t, "alpha", enabled[0].Name())
	assert.Equal(t, "zeta", enabled[1].Name())

	descriptor := skill.DescribeSkill(skill.NewQuerySkill(nil, nil))
	assert.Equal(t, "query_assets", descriptor.Name)
	assert.Equal(t, "2.0.0", descriptor.Version)
	var schema map[string]interface{}
	require.NoError(t, json.Unmarshal(descriptor.InputSchema, &schema))
	properties := schema["properties"].(map[string]interface{})
	queries := properties["queries"].(map[string]interface{})
	assert.Equal(t, "object", queries["type"])
	_, hasGlobalMinProperties := queries["minProperties"]
	assert.False(t, hasGlobalMinProperties, "empty queries must remain valid when query is supplied")
	assert.Equal(t, "string", queries["additionalProperties"].(map[string]interface{})["type"])
	assert.Equal(t, float64(1000), properties["max_assets"].(map[string]interface{})["default"])
	assert.Equal(t, "string", properties["engines"].(map[string]interface{})["items"].(map[string]interface{})["type"])
	assert.Equal(t, float64(1), properties["query"].(map[string]interface{})["minLength"])
	anyOf := schema["anyOf"].([]interface{})
	require.Len(t, anyOf, 2)
	assert.Equal(t, []interface{}{"query"}, anyOf[0].(map[string]interface{})["required"])
	queriesBranch := anyOf[1].(map[string]interface{})
	assert.Equal(t, []interface{}{"queries"}, queriesBranch["required"])
	assert.Equal(t, float64(1), queriesBranch["properties"].(map[string]interface{})["queries"].(map[string]interface{})["minProperties"])
}
