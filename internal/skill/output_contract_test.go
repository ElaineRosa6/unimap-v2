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

func registryWithFofa() *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))
	return registry
}

// 四个技能都必须发布可机读的输出契约：类型、说明、属性，并且说明里要写清
// 空结果和部分成功的含义，否则调用方只能靠猜。
func TestEverySkillPublishesAReadableOutputSchema(t *testing.T) {
	skills := map[string]skill.Skill{
		"query_assets":    skill.NewQuerySkill(&queryServiceSpy{}, &quotaSpy{}),
		"check_quota":     skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()),
		"get_engine_info": skill.NewEngineSkill(registryWithFofa()),
		"query_icp":       skill.NewICPSkill(&icpSearcherSpy{result: newSearchResult()}),
	}

	for name, target := range skills {
		t.Run(name, func(t *testing.T) {
			descriptor := skill.DescribeSkill(target)
			require.NotEmpty(t, descriptor.OutputSchema, "descriptor must carry an output schema")

			var schema map[string]interface{}
			require.NoError(t, json.Unmarshal(descriptor.OutputSchema, &schema))

			assert.Equal(t, "object", schema["type"])
			assert.NotEmpty(t, schema["description"], "output schema needs a description")
			assert.NotEmpty(t, schema["properties"], "output schema needs properties")
		})
	}
}

// schema 只是声明；这里对每个技能真的执行一次，把声明和返回值对齐。任何一边
// 改了而另一边没跟上，这个用例就会失败。
func TestDeclaredOutputContractMatchesExecutionResult(t *testing.T) {
	cases := []struct {
		name   string
		target skill.Skill
		params map[string]interface{}
		// wantKeys 是该形态下必须出现的顶层键：两种返回形态（指定引擎 / 全部
		// 引擎）各自检查自己那一份。
		wantKeys []string
	}{
		{
			name:     "query_assets",
			target:   skill.NewQuerySkill(&queryServiceSpy{}, &quotaSpy{}),
			params:   map[string]interface{}{"queries": map[string]interface{}{"fofa": "title=login"}},
			wantKeys: []string{"assets", "total", "engine_stats", "errors"},
		},
		{
			name:     "check_quota single engine",
			target:   skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()),
			params:   map[string]interface{}{"engine": "fofa"},
			wantKeys: []string{"engine", "status"},
		},
		{
			name:     "check_quota all engines",
			target:   skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()),
			params:   map[string]interface{}{},
			wantKeys: []string{"engines", "status"},
		},
		{
			name:     "get_engine_info single engine",
			target:   skill.NewEngineSkill(registryWithFofa()),
			params:   map[string]interface{}{"engine": "fofa"},
			wantKeys: []string{"name", "query_syntax", "supported_fields"},
		},
		{
			name:     "get_engine_info all engines",
			target:   skill.NewEngineSkill(registryWithFofa()),
			params:   map[string]interface{}{},
			wantKeys: []string{"engines", "info"},
		},
		{
			name:     "query_icp",
			target:   skill.NewICPSkill(&icpSearcherSpy{result: newSearchResult()}),
			params:   map[string]interface{}{"search": "example.com"},
			wantKeys: []string{"search", "page", "page_size", "total", "groups"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := tc.target.Execute(context.Background(), tc.params)
			require.NoError(t, err)

			fields := topLevelKeys(t, result)
			for _, key := range tc.wantKeys {
				assert.Contains(t, fields, key, "documented key missing from the execution result")
			}
			for _, key := range declaredRequired(t, tc.target) {
				assert.Contains(t, fields, key, "schema requires a key the execution result does not return")
			}
		})
	}
}

// 声明为 required 的键在两种返回形态下都必须存在，否则契约会误导调用方。
func TestRequiredOutputKeysHoldForEveryReturnShape(t *testing.T) {
	shapes := []struct {
		name   string
		target skill.Skill
		params map[string]interface{}
	}{
		{"check_quota single", skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()), map[string]interface{}{"engine": "fofa"}},
		{"check_quota all", skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()), map[string]interface{}{}},
		{"query_icp", skill.NewICPSkill(&icpSearcherSpy{result: newSearchResult()}), map[string]interface{}{"search": "example.com"}},
		{"query_assets", skill.NewQuerySkill(&queryServiceSpy{}, &quotaSpy{}), map[string]interface{}{"queries": map[string]interface{}{"fofa": "title=login"}}},
	}

	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			result, err := shape.target.Execute(context.Background(), shape.params)
			require.NoError(t, err)

			fields := topLevelKeys(t, result)
			for _, key := range declaredRequired(t, shape.target) {
				assert.Contains(t, fields, key, "required key missing in this return shape")
			}
		})
	}
}

// ICP 的输出契约必须点名八种类型和它们的字段差异，否则模型会把 app 备案的
// serviceName 当成域名，或者拿域名去查 APP 备案。
func TestICPOutputSchemaDocumentsTypesAndFieldEvidence(t *testing.T) {
	descriptor := skill.DescribeSkill(skill.NewICPSkill(&icpSearcherSpy{}))
	schema := string(descriptor.OutputSchema)

	for _, queryType := range allICPTypes() {
		assert.Contains(t, schema, queryType)
	}
	assert.Contains(t, schema, "domain")
	assert.Contains(t, schema, "serviceName")
	assert.Contains(t, schema, "NOT verified")
	assert.Contains(t, schema, "no violation exists")
}

func topLevelKeys(t *testing.T, result interface{}) map[string]json.RawMessage {
	t.Helper()

	encoded, err := json.Marshal(result)
	require.NoError(t, err)

	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &fields))
	return fields
}

func declaredRequired(t *testing.T, target skill.Skill) []string {
	t.Helper()

	var schema map[string]interface{}
	require.NoError(t, json.Unmarshal(skill.DescribeSkill(target).OutputSchema, &schema))

	raw, ok := schema["required"].([]interface{})
	if !ok {
		return nil
	}
	required := make([]string, 0, len(raw))
	for _, item := range raw {
		if name, ok := item.(string); ok {
			required = append(required, name)
		}
	}
	return required
}

func allICPTypes() []string {
	return []string{"web", "app", "mapp", "kapp", "bweb", "bapp", "bmapp", "bkapp"}
}
