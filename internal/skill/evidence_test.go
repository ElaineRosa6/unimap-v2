package skill_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/evidence"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// evidenceRecorderSpy 记下技能交下来的条目，用来验证参数到契约的映射。
type evidenceRecorderSpy struct {
	entries []evidence.Entry
	result  evidence.RecordResult
	err     error
	// limit 非零时由 MaxEntriesPerCall 报出，用来模拟库配了不同的单次上限。
	limit int
}

func (s *evidenceRecorderSpy) Record(_ context.Context, entries []evidence.Entry) (evidence.RecordResult, error) {
	s.entries = entries
	if s.err != nil {
		return evidence.RecordResult{}, s.err
	}
	return s.result, nil
}

func (s *evidenceRecorderSpy) MaxEntriesPerCall() int {
	if s.limit > 0 {
		return s.limit
	}
	return evidence.DefaultMaxEntriesPerCall
}

func TestSearchEvidenceSkillMetadata(t *testing.T) {
	target := skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{})
	assert.Equal(t, "record_search_evidence", target.Name())
	assert.True(t, target.IsEnabled())
	// 描述里必须写明"不是我们搜的""不可复现""空结果不算没有"三件事。
	assert.Contains(t, target.Description(), "never performs the search")
	assert.Contains(t, target.Description(), "not reproducible")
	assert.Contains(t, target.Description(), "inconclusive")
}

// newEvidenceRecordResult 给契约测试提供一份与真实存储同形的返回值：字段、
// 嵌套结构与空值处理都按线索库的 JSON 形态来。
func newEvidenceRecordResult() evidence.RecordResult {
	foundAt := time.Date(2026, 9, 19, 10, 0, 0, 0, time.UTC)
	return evidence.RecordResult{
		Received:   1,
		Stored:     1,
		Duplicates: 0,
		NewLeads:   1,
		KnownLeads: 1,
		Warnings:   []evidence.Warning{{Index: 0, Message: "found_at was not reported: the recording time was used instead"}},
		Leads: []evidence.Lead{{
			NormalizedURL: "https://example.com/admin",
			URL:           "https://example.com/admin",
			Sightings:     1,
			Queries:       []string{"site:example.com inurl:admin"},
			Clients:       []string{"codex web search"},
			FirstSeenAt:   foundAt,
			LastSeenAt:    foundAt,
			Title:         "后台",
			Source:        evidence.SourceAIClientSearch,
			Caveat:        evidence.Caveat,
		}},
		Source: evidence.SourceAIClientSearch,
		Caveat: evidence.Caveat,
	}
}

func TestSearchEvidenceSkillMapsHitsOntoTheContract(t *testing.T) {
	spy := &evidenceRecorderSpy{result: evidence.RecordResult{Received: 1, Stored: 1, Source: evidence.SourceAIClientSearch, Caveat: evidence.Caveat}}
	foundAt := "2026-09-19T10:00:00+08:00"
	_, err := skill.NewSearchEvidenceSkill(spy).Execute(context.Background(), map[string]interface{}{
		"hits": []interface{}{
			map[string]interface{}{
				"query":    " site:example.com inurl:admin ",
				"url":      "https://example.com/admin",
				"title":    "后台",
				"snippet":  "登录",
				"found_at": foundAt,
				"client":   "codex web search",
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, spy.entries, 1)
	assert.Equal(t, "site:example.com inurl:admin", spy.entries[0].Query)
	assert.Equal(t, "https://example.com/admin", spy.entries[0].URL)
	assert.Equal(t, "后台", spy.entries[0].Title)
	assert.Equal(t, "登录", spy.entries[0].Snippet)
	assert.Equal(t, "codex web search", spy.entries[0].Client)
	want, _ := time.Parse(time.RFC3339, foundAt)
	assert.True(t, spy.entries[0].FoundAt.Equal(want))
}

// 时间读不懂不能丢线索：条目照常交下去，只是把这件事报出来。
func TestSearchEvidenceSkillWarnsOnUnparsableFoundAt(t *testing.T) {
	spy := &evidenceRecorderSpy{result: evidence.RecordResult{Received: 2, Stored: 2, Source: evidence.SourceAIClientSearch, Caveat: evidence.Caveat}}
	result, err := skill.NewSearchEvidenceSkill(spy).Execute(context.Background(), map[string]interface{}{
		"hits": []interface{}{
			map[string]interface{}{"query": "q", "url": "https://a.example.com/x", "found_at": "yesterday"},
			map[string]interface{}{"query": "q", "url": "https://b.example.com/y", "found_at": "2026-09-19T10:00:00Z"},
		},
	})
	require.NoError(t, err)

	require.Len(t, spy.entries, 2)
	assert.True(t, spy.entries[0].FoundAt.IsZero(), "an unparsable timestamp must not be turned into a made-up time")
	assert.False(t, spy.entries[1].FoundAt.IsZero())

	recorded := result.(evidence.RecordResult)
	require.Len(t, recorded.Warnings, 1)
	assert.Equal(t, 0, recorded.Warnings[0].Index)
	assert.Contains(t, recorded.Warnings[0].Message, "RFC3339")
}

func TestSearchEvidenceSkillRequiresHits(t *testing.T) {
	_, err := skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{}).Execute(context.Background(), nil)
	require.Error(t, err)
	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "MISSING_PARAMETER", skillErr.Code)

	_, err = skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{}).Execute(context.Background(), map[string]interface{}{"hits": []interface{}{}})
	require.Error(t, err)
}

func TestSearchEvidenceSkillRefusesOversizedBatches(t *testing.T) {
	hits := make([]interface{}, evidence.DefaultMaxEntriesPerCall+1)
	for index := range hits {
		hits[index] = map[string]interface{}{"query": "q", "url": "https://example.com/x"}
	}
	_, err := skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{}).Execute(context.Background(), map[string]interface{}{"hits": hits})
	require.Error(t, err)
	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "INVALID_PARAMETER", skillErr.Code)
}

// TestSearchEvidenceSkillSchemaDeclaresTheConfiguredBatchLimit 是面向 agent 的那
// 一条：单次上限必须出现在 schema 里，否则模型只能靠撞 INVALID_PARAMETER 去发现
// 它该分几批。这里断言 schema、描述与执行校验三处说的是同一个数——库配了 25，
// 三处就都该是 25。
func TestSearchEvidenceSkillSchemaDeclaresTheConfiguredBatchLimit(t *testing.T) {
	const configured = 25
	target := skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{limit: configured})

	schema := target.GetSchema()
	require.Len(t, schema.Parameters, 1)
	hits := schema.Parameters[0]
	assert.Equal(t, configured, hits.MaxLength, "schema 要写出生效的单次上限")
	assert.Contains(t, hits.Description, "At most 25 hits per call")
	assert.Contains(t, target.Description(), "At most 25 hits per call",
		"描述与 schema 必须同源，不能一个说 25 一个说默认值")

	// 执行校验也得用同一个数：25 条放行，26 条被拒。
	ok := make([]interface{}, configured)
	for index := range ok {
		ok[index] = map[string]interface{}{"query": "q", "url": "https://example.com/x"}
	}
	_, err := target.Execute(context.Background(), map[string]interface{}{"hits": ok})
	require.NoError(t, err)

	_, err = target.Execute(context.Background(), map[string]interface{}{"hits": append(ok, map[string]interface{}{"query": "q", "url": "https://example.com/y"})})
	require.Error(t, err)
	var oversized *skill.SkillError
	require.ErrorAs(t, err, &oversized)
	assert.Equal(t, "INVALID_PARAMETER", oversized.Code)
	assert.Contains(t, oversized.Message, "at most 25 hits per call")
}

func TestSearchEvidenceSkillReportsAStoreFailure(t *testing.T) {
	spy := &evidenceRecorderSpy{err: errors.New("disk full")}
	_, err := skill.NewSearchEvidenceSkill(spy).Execute(context.Background(), map[string]interface{}{
		"hits": []interface{}{map[string]interface{}{"query": "q", "url": "https://example.com/x"}},
	})
	require.Error(t, err)
	var skillErr *skill.SkillError
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "EVIDENCE_RECORD_FAILED", skillErr.Code)

	_, err = skill.NewSearchEvidenceSkill(nil).Execute(context.Background(), map[string]interface{}{
		"hits": []interface{}{map[string]interface{}{"query": "q", "url": "https://example.com/x"}},
	})
	require.Error(t, err)
	require.ErrorAs(t, err, &skillErr)
	assert.Equal(t, "EVIDENCE_STORE_UNAVAILABLE", skillErr.Code)
}

// 技能与真实线索库连起来跑一次：HTTP 入口反序列化后的 []interface{} 形状也要能走通。
func TestSearchEvidenceSkillWorksAgainstTheRealStore(t *testing.T) {
	store := evidence.NewStore(t.TempDir(), 30, 1000)
	result, err := skill.NewSearchEvidenceSkill(store).Execute(context.Background(), map[string]interface{}{
		"hits": []interface{}{
			map[string]interface{}{"query": "site:example.com inurl:admin", "url": "https://example.com/admin", "client": "codex"},
			map[string]interface{}{"query": "site:example.com inurl:admin", "url": "https://example.com/admin#top", "client": "codex"},
		},
	})
	require.NoError(t, err)

	recorded := result.(evidence.RecordResult)
	assert.Equal(t, 2, recorded.Stored)
	assert.Equal(t, 1, recorded.Duplicates)
	require.Len(t, recorded.Leads, 1)
	assert.Equal(t, 2, recorded.Leads[0].Sightings)
	assert.Equal(t, evidence.SourceAIClientSearch, recorded.Leads[0].Source)
	assert.Contains(t, recorded.Leads[0].Caveat, "not from this service")
}

// TestSearchEvidenceSkillDescriptorCarriesTheBatchLimit 守住 agent 真正看到的那一
// 层：/skill/v1/tools 与 MCP tools/list 的 inputSchema 都来自 DescribeSkill，
// 而 maxLength 只有在 ParameterSchema 上有值、descriptor 又会把它吐成 JSON Schema
// 时才到得了那里。少任何一环，模型就只能靠撞错误码发现该分几批。
func TestSearchEvidenceSkillDescriptorCarriesTheBatchLimit(t *testing.T) {
	target := skill.NewSearchEvidenceSkill(&evidenceRecorderSpy{limit: 40})

	descriptor := skill.DescribeSkill(target)
	var schema map[string]interface{}
	require.NoError(t, json.Unmarshal(descriptor.InputSchema, &schema))

	properties := schema["properties"].(map[string]interface{})
	hits := properties["hits"].(map[string]interface{})
	assert.Equal(t, float64(40), hits["maxLength"], "inputSchema 要写出生效的单次上限")
	assert.Equal(t, float64(1), hits["minLength"], "下限仍然在，两条一起才构成完整区间")
}
