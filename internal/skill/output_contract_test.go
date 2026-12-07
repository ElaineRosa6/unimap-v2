package skill_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/processor"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// realisticQueryServiceSpy 返回与 V2QueryService 同形的资产。queryServiceSpy
// 的占位字符串只能验证顶层键，验证不了字段类型。
type realisticQueryServiceSpy struct{}

func (realisticQueryServiceSpy) ExecuteNativeQuery(context.Context, skill.QueryOptions) (skill.NativeQueryResult, error) {
	assets := []*processor.ProcessedAsset{{
		// Headers/Extra 非 nil：转换层总是给出 map，哪怕为空。
		UnifiedAsset: &model.UnifiedAsset{
			IP: "192.0.2.1", Port: 443, Protocol: "https", Host: "example.com", Source: "fofa",
			Headers: map[string]string{}, Extra: map[string]interface{}{"asn": "AS64500"},
		},
		Reliability: processor.ReliabilityL2,
		SourceCount: 2,
		Sources:     []string{"fofa", "hunter"},
		Verified:    true,
	}}
	// hunter 那一条走失败形态：既验证 errors，也验证 sources 里的错误分支。
	fofa := &engine.SearchResult{
		Assets:     []*model.Asset{{IP: "192.0.2.1", Port: 443}},
		Pagination: engine.Pagination{PageSize: 50, UpstreamTotal: 120, UpstreamTotalKnown: true},
	}
	fofa.FinishPagination()
	hunter := &engine.SearchResult{Pagination: engine.Pagination{PageSize: 50}}
	hunter.FinishPagination()
	// outcome 因此必须是 partial：有引擎答了，也有引擎没答。
	return skill.NativeQueryResult{
		Assets: assets,
		Errors: []string{"hunter: upstream 503"},
		Sources: map[string]executor.EngineResultStats{
			"fofa":   {Engine: "fofa", TotalAssets: 1, Duration: 12, Pagination: fofa.Pagination},
			"hunter": {Engine: "hunter", TotalAssets: 0, Duration: 8, Error: "upstream 503", Pagination: hunter.Pagination},
		},
		Outcome: executor.OutcomePartial,
	}, nil
}

func (realisticQueryServiceSpy) ResolveEngines(engines []string) []string {
	if len(engines) == 0 {
		return []string{"fofa", "hunter"}
	}
	return append([]string(nil), engines...)
}

// emptyResultQueryServiceSpy 返回"成功但没有结果"：资产是空数组、errors 与
// engine_stats 都是 nil。契约把它们声明成 array/object，序列化后不能是 null。
type emptyResultQueryServiceSpy struct{}

func (emptyResultQueryServiceSpy) ExecuteNativeQuery(context.Context, skill.QueryOptions) (skill.NativeQueryResult, error) {
	// 成功但没有结果：资产是空数组，errors 与 sources 都是 nil。契约把它们声明成
	// array/object，序列化后不能是 null；outcome 仍然是 succeeded。
	return skill.NativeQueryResult{Assets: []*processor.ProcessedAsset{}, Outcome: executor.OutcomeSucceeded}, nil
}

func (emptyResultQueryServiceSpy) ResolveEngines([]string) []string { return []string{"fofa"} }

func registryWithFofa() *engine.EngineRegistry {
	registry := engine.NewEngineRegistry()
	registry.Register("fofa", engine.NewFofaAdapter("key", "user@example.test"))
	return registry
}

// 四个技能都必须发布可机读的输出契约：类型、说明、属性，并且说明里要写清
// 空结果和部分成功的含义，否则调用方只能靠猜。
func TestEverySkillPublishesAReadableOutputSchema(t *testing.T) {
	skills := map[string]skill.Skill{
		"query_assets":           skill.NewQuerySkill(&queryServiceSpy{}, &quotaSpy{}),
		"check_quota":            skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()),
		"get_engine_info":        skill.NewEngineSkill(registryWithFofa()),
		"query_icp":              skill.NewICPSkill(&icpSearcherSpy{result: newSearchResult()}),
		"query_company":          skill.NewCompanySkill(&companyQuerierSpy{result: newCompanyResult()}),
		"parse_company_search":   skill.NewCompanySearchSkill(),
		"self_check":             skill.NewSelfCheckSkill(selfCheckSource),
		"list_dorks":             skill.NewDorkSkill(nil),
		"record_search_evidence": skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{result: newEvidenceRecordResult()}),
		"expand_entity":          skill.NewReconSkill(&reconRunnerSpy{result: newReconRunResult()}),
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
			wantKeys: []string{"assets", "total", "engine_stats", "errors", "sources"},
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
		{
			name:     "query_company",
			target:   skill.NewCompanySkill(&companyQuerierSpy{result: newCompanyResult()}),
			params:   map[string]interface{}{"company": "腾讯云计算（北京）有限责任公司", "dimension": "B1"},
			wantKeys: []string{"outcome", "dimension", "dimension_label", "group", "entid", "company_name", "records", "record_count", "upstream_total", "key_id"},
		},
		{
			name:     "fetch_company_page",
			target:   skill.NewCompanyPageSkill(newCompanyPageCapturerSpy()),
			params:   map[string]interface{}{"url": "https://aiqicha.baidu.com/company_detail_66737550276977"},
			wantKeys: []string{"source_url", "pid", "name", "unified_code", "legal_person", "status", "scope", "logged_in"},
		},
		{
			name:   "parse_company_search",
			target: skill.NewCompanySearchSkill(),
			params: map[string]interface{}{"url": searchPageURL, "content": searchPageContent},
			wantKeys: []string{
				"source_url", "keyword", "outcome", "captured_from", "logged_in",
				"hits", "subjects", "next_step", "caveats",
			},
		},
		{
			name:     "list_dorks",
			target:   skill.NewDorkSkill(nil),
			params:   map[string]interface{}{"target": "example.com", "groups": []interface{}{"login"}},
			wantKeys: []string{"channel", "groups", "total", "how_to_run", "caveat"},
		},
		{
			name:     "record_search_evidence",
			target:   skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{result: newEvidenceRecordResult()}),
			params:   map[string]interface{}{"hits": []interface{}{map[string]interface{}{"query": "q", "url": "https://example.com/x"}}},
			wantKeys: []string{"received", "stored", "duplicates", "new_leads", "known_leads", "leads", "source", "caveat"},
		},
		{
			name:     "expand_entity",
			target:   skill.NewReconSkill(&reconRunnerSpy{result: newReconRunResult()}),
			params:   map[string]interface{}{"unit_names": []interface{}{"深圳市腾讯计算机系统有限公司"}},
			wantKeys: []string{"run_id", "subjects", "equity", "equity_count", "root_domains", "assets", "asset_count", "dedupe_rate", "relations", "stages", "budget", "uncertain", "truncated", "caveat"},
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
		{"query_company", skill.NewCompanySkill(&companyQuerierSpy{result: newCompanyResult()}), map[string]interface{}{"company": "腾讯云计算（北京）有限责任公司", "dimension": "B1"}},
		{"query_company ambiguous", skill.NewCompanySkill(&companyQuerierSpy{result: newAmbiguousCompanyResult()}), map[string]interface{}{"company": "腾讯", "dimension": "B1"}},
		{"query_company due_diligence", skill.NewCompanySkill(&companyQuerierSpy{profileResult: newDueDiligenceCompanyResult()}), map[string]interface{}{"company": "腾讯云计算（北京）有限责任公司", "dimension": "尽调"}},
		{"fetch_company_page", skill.NewCompanyPageSkill(newCompanyPageCapturerSpy()), map[string]interface{}{"url": "https://aiqicha.baidu.com/company_detail_66737550276977"}},
		{"parse_company_search", skill.NewCompanySearchSkill(), map[string]interface{}{"url": searchPageURL, "content": searchPageContent}},
		{"parse_company_search no entries", skill.NewCompanySearchSkill(), map[string]interface{}{"url": searchPageURL, "content": searchPageWithoutEntries}},
		{"self_check", skill.NewSelfCheckSkill(selfCheckSource), nil},
		{"list_dorks", skill.NewDorkSkill(nil), map[string]interface{}{"target": "example.com"}},
		{"list_dorks raw", skill.NewDorkSkill(nil), nil},
		{"record_search_evidence", skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{result: newEvidenceRecordResult()}), map[string]interface{}{"hits": []interface{}{map[string]interface{}{"query": "q", "url": "https://example.com/x"}}}},
		{"expand_entity", skill.NewReconSkill(&reconRunnerSpy{result: newReconRunResult()}), map[string]interface{}{"unit_names": []interface{}{"深圳市腾讯计算机系统有限公司"}}},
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

// 声明的契约要与真实返回值逐字段对齐：这里把执行结果按 outputSchema 走一遍
// 真正的 JSON Schema 校验，而不是只数顶层键。类型、必填项和嵌套结构写错了
// 都会被这个用例拦下。
func TestDeclaredOutputSchemaValidatesRealResults(t *testing.T) {
	shapes := []struct {
		name   string
		target skill.Skill
		params map[string]interface{}
	}{
		{"query_assets", skill.NewQuerySkill(realisticQueryServiceSpy{}, &quotaSpy{}), map[string]interface{}{"queries": map[string]interface{}{"fofa": "title=login", "hunter": "web.title=login"}}},
		{"query_assets legacy", skill.NewQuerySkill(realisticQueryServiceSpy{}, &quotaSpy{}), map[string]interface{}{"query": "title=login", "engines": []interface{}{"fofa"}}},
		{"query_assets empty success", skill.NewQuerySkill(emptyResultQueryServiceSpy{}, &quotaSpy{}), map[string]interface{}{"query": "title=login", "engines": []interface{}{"fofa"}}},
		{"check_quota single", skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()), map[string]interface{}{"engine": "fofa"}},
		{"check_quota all", skill.NewQuotaSkill(&quotaSpy{}, registryWithFofa()), map[string]interface{}{}},
		{"get_engine_info single", skill.NewEngineSkill(registryWithFofa()), map[string]interface{}{"engine": "fofa"}},
		{"get_engine_info all", skill.NewEngineSkill(registryWithFofa()), map[string]interface{}{}},
		{"query_icp", skill.NewICPSkill(&icpSearcherSpy{result: newSearchResult()}), map[string]interface{}{"search": "example.com"}},
		{"query_company", skill.NewCompanySkill(&companyQuerierSpy{result: newCompanyResult()}), map[string]interface{}{"company": "腾讯云计算（北京）有限责任公司", "dimension": "B1"}},
		{"query_company ambiguous", skill.NewCompanySkill(&companyQuerierSpy{result: newAmbiguousCompanyResult()}), map[string]interface{}{"company": "腾讯", "dimension": "B1"}},
		{"query_company empty", skill.NewCompanySkill(&companyQuerierSpy{result: newEmptyCompanyResult()}), map[string]interface{}{"entid": "757HLcSHedY", "dimension": "B2"}},
		{"query_company due_diligence plan", skill.NewCompanySkill(&companyQuerierSpy{profileResult: newDueDiligenceCompanyResult()}), map[string]interface{}{"company": "腾讯云计算（北京）有限责任公司", "dimension": "due_diligence"}},
		{"fetch_company_page", skill.NewCompanyPageSkill(newCompanyPageCapturerSpy()), map[string]interface{}{"url": "https://aiqicha.baidu.com/company_detail_66737550276977"}},
		{"parse_company_search", skill.NewCompanySearchSkill(), map[string]interface{}{"url": searchPageURL, "content": searchPageContent}},
		{"parse_company_search no entries", skill.NewCompanySearchSkill(), map[string]interface{}{"url": searchPageURL, "content": searchPageWithoutEntries}},
		{"self_check", skill.NewSelfCheckSkill(selfCheckSource), nil},
		{"list_dorks", skill.NewDorkSkill(nil), map[string]interface{}{"target": "example.com"}},
		{"list_dorks raw", skill.NewDorkSkill(nil), nil},
		{"record_search_evidence", skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{result: newEvidenceRecordResult()}), map[string]interface{}{"hits": []interface{}{map[string]interface{}{"query": "q", "url": "https://example.com/x"}}}},
		{"expand_entity", skill.NewReconSkill(&reconRunnerSpy{result: newReconRunResult()}), map[string]interface{}{"unit_names": []interface{}{"深圳市腾讯计算机系统有限公司"}}},
		{"expand_entity keyword only", skill.NewReconSkill(&reconRunnerSpy{result: newReconRunResult()}), map[string]interface{}{"keyword": "腾讯"}},
	}

	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			result, err := shape.target.Execute(context.Background(), shape.params)
			require.NoError(t, err)

			descriptor := skill.DescribeSkill(shape.target)
			require.NotEmpty(t, descriptor.OutputSchema)

			var schema jsonschema.Schema
			require.NoError(t, json.Unmarshal(descriptor.OutputSchema, &schema))
			resolved, err := schema.Resolve(nil)
			require.NoError(t, err, "declared output schema must itself be a valid schema")

			encoded, err := json.Marshal(result)
			require.NoError(t, err)
			var instance interface{}
			require.NoError(t, json.Unmarshal(encoded, &instance))

			assert.NoError(t, resolved.Validate(instance), "execution result does not satisfy the declared output schema")
		})
	}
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
