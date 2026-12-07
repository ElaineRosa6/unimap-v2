package skill

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/evidence"
)

// EvidenceRecorder 是技能需要的线索库视图。抽成接口，测试就能用假库，不必写盘。
type EvidenceRecorder interface {
	Record(ctx context.Context, entries []evidence.Entry) (evidence.RecordResult, error)
	// MaxEntriesPerCall 报出这个库实际生效的单次回填上限。技能用它生成 schema，
	// 所以"一次最多交多少条"始终是库说的那个数，不会两边说两个值。
	MaxEntriesPerCall() int
}

// SearchEvidenceSkill 接收调用方搜到的命中，入库、去重、标注来源。
//
// 它是 P3 执行层 A 的落点：搜索由调用方自己的 websearch（或它挂的搜索类 MCP）
// 完成，服务端只收起结果。所以返回值里必须带来源与不确定性——缺了就等于把
// "AI 搜到的线索"冒充成"我们查过的事实"。
type SearchEvidenceSkill struct {
	recorder EvidenceRecorder
	// maxEntriesPerCall 是构造时从 recorder 读来的生效上限。recorder 为 nil 或
	// 没实现这个方法时用内置默认值，Execute 的校验与 schema 说的是同一个数。
	maxEntriesPerCall int
}

// NewSearchEvidenceSkill 建一个回填工具；recorder 为 nil 时 Execute 报错，调用方
// 应当在装配阶段就决定要不要注册这个工具。
func NewSearchEvidenceSkill(recorder EvidenceRecorder) *SearchEvidenceSkill {
	limit := evidence.DefaultMaxEntriesPerCall
	if typed, ok := recorder.(interface{ MaxEntriesPerCall() int }); ok && typed.MaxEntriesPerCall() > 0 {
		limit = typed.MaxEntriesPerCall()
	}
	return &SearchEvidenceSkill{recorder: recorder, maxEntriesPerCall: limit}
}

func (s *SearchEvidenceSkill) Name() string {
	return "record_search_evidence"
}

// searchEvidenceSkillDescription 写清三件事：这些线索不是我们搜的、我们不去搜、
// 空结果不算"没有"。最后一条是硬约束：搜索后端忽略操作符时返回的就是空集。
//
// 单次条数上限不写死在这段文字里：它按库的生效值生成，见 GetSchema。写死就会出现
// "描述说 1000、库实际只收 50"这种描述与实现不符的情况。
func (s *SearchEvidenceSkill) Description() string {
	return fmt.Sprintf("Record and de-duplicate leads that the calling client found with its own search, so that every hit becomes traceable evidence instead of a lost URL. Send one entry per hit: the query that produced it (required - without it the lead cannot be traced), the url (required), and optionally title, snippet, the RFC3339 time you saw it (found_at) and the client you searched with. At most %d hits per call: split a larger batch into several calls. Entries are de-duplicated by normalised URL (lowercased scheme and host, default port and fragment dropped, userinfo never stored); repeat sightings of the same URL are kept as separate sightings so first_seen_at, last_seen_at and every query/client stay queryable. This service never performs the search and never contacts a search engine, so the stored evidence is not reproducible and may be incomplete: every stored lead carries source=ai_client_search and an explicit caveat. An entry without query or url is rejected individually and reported in rejected[] rather than failing the batch. Treat an empty upstream search result as inconclusive: a search backend that ignores site:/inurl:/filetype: returns an empty set, which is not proof that nothing exists.", s.maxEntriesPerCall)
}

func (s *SearchEvidenceSkill) Version() string {
	return "1.0.0"
}

func (s *SearchEvidenceSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hits := paramObjectSlice(params, "hits")
	if len(hits) == 0 {
		return nil, ErrMissingParameter("hits")
	}
	if len(hits) > s.maxEntriesPerCall {
		return nil, &SkillError{
			Code:    "INVALID_PARAMETER",
			Message: fmt.Sprintf("at most %d hits per call, got %d", s.maxEntriesPerCall, len(hits)),
		}
	}
	if s.recorder == nil {
		return nil, &SkillError{
			Code:    "EVIDENCE_STORE_UNAVAILABLE",
			Message: "evidence store is not configured",
		}
	}

	entries := make([]evidence.Entry, 0, len(hits))
	unparsableFoundAt := make([]int, 0)
	for index, hit := range hits {
		entry := evidence.Entry{
			Query:   mapStringValue(hit, "query"),
			URL:     mapStringValue(hit, "url"),
			Title:   mapStringValue(hit, "title"),
			Snippet: mapStringValue(hit, "snippet"),
			Client:  mapStringValue(hit, "client"),
		}
		if raw := mapStringValue(hit, "found_at"); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				// 时间读不懂不丢线索：交给存储层按入库时间补上，同时把这件事报出来。
				unparsableFoundAt = append(unparsableFoundAt, index)
			} else {
				entry.FoundAt = parsed
			}
		}
		entries = append(entries, entry)
	}

	result, err := s.recorder.Record(ctx, entries)
	if err != nil {
		return nil, &SkillError{Code: "EVIDENCE_RECORD_FAILED", Message: err.Error()}
	}
	for _, index := range unparsableFoundAt {
		result.Warnings = append(result.Warnings, evidence.Warning{
			Index:   index,
			Message: "found_at is not an RFC3339 timestamp: the recording time was used for this sighting instead",
		})
	}
	sort.SliceStable(result.Warnings, func(i, j int) bool { return result.Warnings[i].Index < result.Warnings[j].Index })
	return result, nil
}

func (s *SearchEvidenceSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "record_search_evidence",
		Description: s.Description(),
		Parameters: []ParameterSchema{
			{
				Name:          "hits",
				Type:          "array",
				Description:   fmt.Sprintf("The hits you found with your own search, one object per hit. Send the query that produced it and the time you saw it, otherwise the lead is stored without a usable source. At most %d hits per call: split a larger batch into several calls", s.maxEntriesPerCall),
				Required:      true,
				ItemsType:     "object",
				ItemsRequired: []string{"query", "url"},
				ItemsProperties: map[string]interface{}{
					"query":    scalarProp("string", "The query you ran (the dork text, or whatever produced this hit); required"),
					"url":      scalarProp("string", "The hit URL; required. http/https only, and any userinfo is dropped before storage"),
					"title":    scalarProp("string", "Result title as your search backend gave it"),
					"snippet":  scalarProp("string", "Result snippet as your search backend gave it"),
					"found_at": scalarProp("string", "When you saw this hit, RFC3339 (e.g. 2026-09-19T10:00:00+08:00). When it is missing or unparsable the recording time is used and a warning is returned"),
					"client":   scalarProp("string", "Which search capability you used, e.g. codex web search or the name of a search MCP"),
				},
				MinLength: 1,
				MaxLength: s.maxEntriesPerCall,
			},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "What the store did with this batch: received, stored, duplicates, new_leads, known_leads, rejected[] (entries that had no usable url or query, with the reason), warnings[] (entries that were stored with a caveat, e.g. a missing timestamp), and leads[] - the current state of every lead this batch touched, including its earlier sightings, newest first. stored counts every sighting written, including duplicates of a URL already known: a repeat sighting is evidence too. Every lead carries source=ai_client_search and caveat, because this service never sent the query and cannot reproduce it",
			Required:    []string{"received", "stored", "duplicates", "new_leads", "known_leads", "leads", "source", "caveat"},
			Properties: map[string]interface{}{
				"received":    scalarProp("integer", "Hits in this batch, before validation"),
				"stored":      scalarProp("integer", "Sightings written to the store (accepted entries, including URLs already known)"),
				"duplicates":  scalarProp("integer", "Accepted entries whose URL was already in the store; they are still written"),
				"new_leads":   scalarProp("integer", "URLs seen for the first time in this batch"),
				"known_leads": scalarProp("integer", "Distinct leads in the store after this batch"),
				"rejected": arrayProp("Entries that could not be stored, with the index they had in the request", objectProp(
					"One rejected entry",
					[]string{"index", "reason"},
					map[string]interface{}{
						"index":  scalarProp("integer", "Zero-based position in hits"),
						"url":    scalarProp("string", "The url as sent, when there was one"),
						"reason": scalarProp("string", "Why it was rejected, e.g. url is empty, only http/https urls are accepted, query is empty"),
					})),
				"warnings": arrayProp("Entries that were stored but need a caveat, e.g. a missing or unparsable found_at", objectProp(
					"One warning",
					[]string{"index", "message"},
					map[string]interface{}{
						"index":   scalarProp("integer", "Zero-based position in hits"),
						"message": scalarProp("string", "What the store did instead"),
					})),
				"leads":  arrayProp("Current state of every lead this batch touched, newest sighting first", evidenceLeadSchema()),
				"source": scalarProp("string", "Always ai_client_search: these leads came from the calling client's search, not from this service"),
				"caveat": scalarProp("string", "The uncertainty statement that travels with every lead: incomplete, not reproducible, verify before treating as fact"),
			},
		},
	}
}

func (s *SearchEvidenceSkill) IsEnabled() bool {
	return true
}

func evidenceLeadSchema() map[string]interface{} {
	return objectProp(
		"One de-duplicated lead with its sightings aggregated",
		[]string{"normalized_url", "url", "sightings", "first_seen_at", "last_seen_at", "source", "caveat"},
		map[string]interface{}{
			"normalized_url": scalarProp("string", "The de-duplication key: lowercased scheme and host, default port and fragment dropped, userinfo removed"),
			"url":            scalarProp("string", "The URL as most recently reported"),
			"sightings":      scalarProp("integer", "How many times this URL has been reported in total"),
			"queries":        stringListProp("Every query that produced a sighting, in first-seen order"),
			"clients":        stringListProp("Every client that reported a sighting, in first-seen order"),
			"first_seen_at":  scalarProp("string", "Earliest reported sighting (RFC3339); equals the recording time when the client reported none"),
			"last_seen_at":   scalarProp("string", "Most recent reported sighting (RFC3339)"),
			"title":          scalarProp("string", "Title from the most recent sighting that had one"),
			"snippet":        scalarProp("string", "Snippet from the most recent sighting that had one"),
			"source":         scalarProp("string", "Always ai_client_search"),
			"caveat":         scalarProp("string", "The uncertainty statement for this lead"),
		})
}
