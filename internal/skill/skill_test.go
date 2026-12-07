package skill_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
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
	assert.Equal(t, true, info["enabled"])
	rateLimit, ok := info["rate_limit"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, 5, rateLimit["qps"])

	// get_engine_info 是 LLM 唯一能拿到语法的地方，必须把速查表整份交出去；
	// 只给一句 "Supports: ..." 等于让模型自己猜运算符和字段名。
	querySyntax, ok := info["query_syntax"].(engine.QuerySyntaxInfo)
	require.True(t, ok, "query_syntax 应当是结构化速查表")
	assert.NotEmpty(t, querySyntax.Operators)
	assert.NotEmpty(t, querySyntax.FieldFormat)
	assert.NotEmpty(t, querySyntax.Quoting)
	assert.NotEmpty(t, querySyntax.ExampleSimple)
	assert.NotEmpty(t, querySyntax.ExampleCombined)
	assert.NotEmpty(t, querySyntax.ExampleComplex)
	assert.NotEmpty(t, querySyntax.Notes)
	assert.NotEmpty(t, querySyntax.Provenance)
	assert.Contains(t, querySyntax.Provenance, "未用真实账号回跑验证")
	assert.NotEmpty(t, info["supported_fields"])
}

// get_engine_info 有两种返回形态，query_syntax 里的字段两种都得声明出来。
// 漏声明的那一侧，客户端那边的 schema 校验会把它当成未知字段，来源标注就传不出去。
func TestEngineSkillSchemaDeclaresSyntaxProvenanceInBothForms(t *testing.T) {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))
	descriptor := skill.DescribeSkill(skill.NewEngineSkill(registry))

	var output map[string]interface{}
	require.NoError(t, json.Unmarshal(descriptor.OutputSchema, &output))
	properties := output["properties"].(map[string]interface{})

	single := properties["query_syntax"].(map[string]interface{})
	provenance := single["properties"].(map[string]interface{})["provenance"].(map[string]interface{})
	assert.Equal(t, "string", provenance["type"])
	assert.Contains(t, provenance["description"], "how much to trust it")

	info := properties["info"].(map[string]interface{})
	nested := info["additionalProperties"].(map[string]interface{})["properties"].(map[string]interface{})["query_syntax"].(map[string]interface{})
	assert.Contains(t, nested["properties"].(map[string]interface{}), "provenance")

	assert.Contains(t, descriptor.Description, "how much to trust it",
		"工具说明要点出来源标注的存在，模型才会去读它")
	assert.Contains(t, output["description"], "provenance")
}

// 模型要先知道"去哪查语法"才会去查。工具说明里不点名 get_engine_info，
// 它就只会照训练里的印象写查询。
func TestQuerySkillPointsAtTheEngineSyntaxReference(t *testing.T) {
	querySkill := skill.NewQuerySkill(&queryServiceSpy{}, &quotaSpy{})
	assert.Contains(t, querySkill.Description(), "get_engine_info",
		"query_assets 的说明要指出语法速查表在哪")

	schema := querySkill.GetSchema()
	assert.Contains(t, schema.Description, "get_engine_info")

	parameters := make(map[string]skill.ParameterSchema, len(schema.Parameters))
	for _, parameter := range schema.Parameters {
		parameters[parameter.Name] = parameter
	}
	assert.Contains(t, parameters["queries"].Description, "get_engine_info")
	assert.Contains(t, parameters["query"].Description, "get_engine_info")

	// engines 的取值列表要写全，漏掉的引擎等于告诉模型它不存在。
	engines := parameters["engines"].Description
	for _, name := range []string{"fofa", "hunter", "quake", "zoomeye", "shodan"} {
		assert.Contains(t, engines, name)
	}
}

type queryServiceSpy struct {
	nativeCalls int
	nativeQuery map[string]string
	nativeOpts  skill.QueryOptions
	resolved    []string
	// resolveTo 模拟"当前只启用了这些引擎"；nil 表示不做过滤，原样返回请求的引擎。
	resolveTo []string
}

func (s *queryServiceSpy) ExecuteNativeQuery(_ context.Context, opts skill.QueryOptions) (skill.NativeQueryResult, error) {
	s.nativeCalls++
	s.nativeOpts = opts
	s.nativeQuery = make(map[string]string, len(opts.Queries))
	for name, query := range opts.Queries {
		s.nativeQuery[name] = query
	}
	return skill.NativeQueryResult{
		Assets: []interface{}{"native-asset"},
		Sources: map[string]executor.EngineResultStats{
			"fofa":   {Engine: "fofa", TotalAssets: 1},
			"hunter": {Engine: "hunter", TotalAssets: 1},
		},
		Outcome: executor.OutcomeSucceeded,
	}, nil
}

func (s *queryServiceSpy) ResolveEngines(engines []string) []string {
	// resolveTo 非 nil 时模拟真实适配器：不传引擎就返回全部已启用的引擎，
	// 传了就把请求的引擎过滤到已启用的子集。
	if s.resolveTo != nil {
		if len(engines) == 0 {
			return append([]string(nil), s.resolveTo...)
		}
		var resolved []string
		for _, name := range engines {
			for _, available := range s.resolveTo {
				if name == available {
					resolved = append(resolved, name)
				}
			}
		}
		return resolved
	}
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

func (s *quotaSpy) GetQuotaStatus(context.Context, string) (map[string]interface{}, error) {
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

	assert.Equal(t, 1, queryService.nativeCalls)
	assert.Equal(t, map[string]string{
		"fofa":   "title=TARGET",
		"hunter": "web.title=TARGET",
	}, queryService.nativeQuery)
	assert.Equal(t, []string{"fofa", "hunter"}, quota.checked, "quota checks must be deterministic")
	assert.Equal(t, 1, result.(map[string]interface{})["total"])
}

func TestQuerySkillForwardsExecutionOptions(t *testing.T) {
	queryService := &queryServiceSpy{}
	querySkill := skill.NewQuerySkill(queryService, nil)

	_, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"queries":         map[string]interface{}{"fofa": "title=TARGET"},
		"mode":            "aggressive",
		"verify_alive":    true,
		"min_reliability": 2,
		"max_assets":      25,
	})
	require.NoError(t, err)

	assert.Equal(t, skill.QueryOptions{
		Queries:        map[string]string{"fofa": "title=TARGET"},
		Mode:           "aggressive",
		PageSize:       50,
		MaxAssets:      25,
		Page:           1,
		VerifyAlive:    true,
		MinReliability: 2,
	}, queryService.nativeOpts)
}

// max_assets 是结果预算，page_size 是上游页宽：两者不能再互相冒充，page 是
// 上游续页位置。F5 的根因就是这三者被揉成了一个数。
func TestQuerySkillKeepsPageSizeMaxAssetsAndPageApart(t *testing.T) {
	queryService := &queryServiceSpy{}
	querySkill := skill.NewQuerySkill(queryService, nil)

	_, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"queries":    map[string]interface{}{"fofa": "title=TARGET"},
		"page_size":  10,
		"max_assets": 3,
		"page":       4,
	})
	require.NoError(t, err)

	assert.Equal(t, 10, queryService.nativeOpts.PageSize, "page_size controls the upstream width")
	assert.Equal(t, 3, queryService.nativeOpts.MaxAssets, "max_assets stays the result budget")
	assert.Equal(t, 4, queryService.nativeOpts.Page, "page selects the upstream continuation")
}
func TestQuerySkillLegacyQueryAndMissingContract(t *testing.T) {
	queryService := &queryServiceSpy{resolved: []string{"mock"}}
	querySkill := skill.NewQuerySkill(queryService, nil)

	_, err := querySkill.Execute(context.Background(), map[string]interface{}{"query": "port=443"})
	require.NoError(t, err)
	assert.Equal(t, 1, queryService.nativeCalls)
	assert.Equal(t, map[string]string{"mock": "port=443"}, queryService.nativeQuery)

	_, err = querySkill.Execute(context.Background(), map[string]interface{}{
		"query":   "title=login",
		"queries": map[string]interface{}{},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, queryService.nativeCalls, "an empty native map falls back to the broadcast query")
	assert.Equal(t, map[string]string{"mock": "title=login"}, queryService.nativeQuery)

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

func TestQuerySkillNamesUnavailableEngines(t *testing.T) {
	queryService := &queryServiceSpy{resolveTo: []string{"fofa"}}
	querySkill := skill.NewQuerySkill(queryService, &quotaSpy{})

	_, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"query":   "title=TARGET",
		"engines": []string{"hunter"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "hunter", "错误里要指出请求的是哪个引擎")
	assert.Contains(t, err.Error(), "fofa", "错误里要列出实际可用的引擎")
	assert.Equal(t, 0, queryService.nativeCalls, "引擎不可用时不应发起查询")
}

func TestQuerySkillReportsWhenNoEngineIsEnabled(t *testing.T) {
	queryService := &queryServiceSpy{resolveTo: []string{}}
	querySkill := skill.NewQuerySkill(queryService, &quotaSpy{})

	_, err := querySkill.Execute(context.Background(), map[string]interface{}{
		"query": "title=TARGET",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "no engine", "一个引擎都没启用时要直接说清楚")
	assert.Equal(t, 0, queryService.nativeCalls)
}
