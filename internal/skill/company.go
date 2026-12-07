package skill

import (
	"context"
	"fmt"
	"strings"

	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
)

// CompanyQuerier 是技能需要的风鸟客户端视图，便于用假客户端测试技能本身。
type CompanyQuerier interface {
	Query(ctx context.Context, request fengniao.QueryRequest) (*fengniao.QueryResult, error)
	QueryProfile(ctx context.Context, request fengniao.ProfileRequest) (*fengniao.QueryResult, error)
}

// CompanySkill 查企业工商与风险数据（风鸟上游）。上游只认中文关键词，且所有维度
// 查询都用 entid——不知道这两点就会把"简称查不到"当成"这家公司不存在"。
type CompanySkill struct {
	querier CompanyQuerier
}

// companySkillDescription 写一次、两处用（技能描述与 schema 描述），避免漂移。
// 必须写死的三件事：关键词要中文、简称会命中多家、每个维度都要先定主体。
const companySkillDescription = "Query China company registration and risk data from Fengniao (风鸟/Riskbird): basic business registration, shareholders, key personnel, outbound investments, registration changes, and the risk dimensions (被执行人, 失信被执行人, 限制高消费, 经营异常, 严重违法, 行政处罚). Pass a Chinese company name or an entid, plus the dimension to fetch; dimension=due_diligence (尽调) instead queries all eleven dimensions for one subject in a single call and returns them in dimensions. Every dimension resolves through the same subject id: a name is fuzzy-searched first and the query only proceeds when the match is unambiguous. Several matches come back as outcome=ambiguous with the candidate list, and the caller must confirm one company and re-query with its entid, because guessing a subject silently returns another company's data. English keywords never match: the upstream index is Chinese-only. Outcomes: ok (records returned), empty (the upstream answered but this dimension has no record), no_match (no company matched the name) and ambiguous (several companies matched). A rejected api key or an exhausted daily quota is an error, not an empty result. Records keep the upstream field names, which differ per dimension."

func NewCompanySkill(querier CompanyQuerier) *CompanySkill {
	return &CompanySkill{querier: querier}
}

func (s *CompanySkill) Name() string { return "query_company" }

func (s *CompanySkill) Description() string { return companySkillDescription }

func (s *CompanySkill) Version() string { return "1.0.0" }

func (s *CompanySkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	dimensionRaw := strings.TrimSpace(paramString(params, "dimension"))
	if dimensionRaw == "" {
		return nil, ErrMissingParameter("dimension")
	}
	keyword := paramString(params, "company")
	entid := paramString(params, "entid")
	if strings.TrimSpace(keyword) == "" && strings.TrimSpace(entid) == "" {
		return nil, ErrMissingParameter("company (a Chinese company name) or entid")
	}
	if s.querier == nil {
		return nil, ErrCompanyQueryFailed(fengniao.ErrNotConfigured)
	}

	// 尽调方案要先于单个维度解析：它是"一次查多个维度"，不是某一个维度号。
	if profile, ok := fengniao.ParseProfile(dimensionRaw); ok {
		result, err := s.querier.QueryProfile(ctx, fengniao.ProfileRequest{Keyword: keyword, EntID: entid, Profile: profile})
		if err != nil {
			return nil, ErrCompanyQueryFailed(err)
		}
		return result, nil
	}
	dimension, err := fengniao.ParseDimension(dimensionRaw)
	if err != nil {
		return nil, ErrCompanyQueryFailed(err)
	}
	result, err := s.querier.Query(ctx, fengniao.QueryRequest{Keyword: keyword, EntID: entid, Dimension: dimension})
	if err != nil {
		return nil, ErrCompanyQueryFailed(err)
	}
	return result, nil
}

func (s *CompanySkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "query_company",
		Description: companySkillDescription,
		Parameters: []ParameterSchema{
			{
				Name:        "dimension",
				Type:        "string",
				Description: "Which dataset to fetch: " + companyDimensionNotes() + ". Chinese aliases from the upstream keyword table also work (股东, 老赖, 限高, 工商变更). Pass " + fengniao.ProfileDueDiligence + " (尽调) to fetch all eleven dimensions of one subject in a single call; the per-dimension results are then in dimensions and records stays empty",
				Required:    true,
			},
			{
				Name:        "company",
				Type:        "string",
				Description: "Chinese company short or full name, e.g. 腾讯 or 深圳市腾讯计算机系统有限公司. It is fuzzy-searched first; several matches come back as outcome=ambiguous and must be confirmed. English names never match",
				Required:    false,
				MinLength:   1,
			},
			{
				Name:        "entid",
				Type:        "string",
				Description: "Subject id from a previous call (the entid field). Use it to query another dimension of an already-confirmed company without searching again; a company name or a credit code is not accepted",
				Required:    false,
				MinLength:   1,
			},
		},
		RequiredAlternatives: []SchemaAlternative{
			{Required: []string{"company"}},
			{Required: []string{"entid"}},
		},
		Returns: ReturnSchema{
			Type:        "object",
			Description: "One company, one dimension (or one due_diligence plan). Read outcome first: ok means records were returned, empty means the upstream answered and this dimension has no record, no_match means no company matched the name, and ambiguous means several companies matched, so the caller must pick one from candidates and re-query with its entid. Records keep the upstream field names, so they differ per dimension; empty and no_match always carry zero records. In due_diligence mode records is empty and dimensions carries one entry per dimension in plan order, with failures listing the dimensions that individually failed",
			Required:    []string{"outcome", "dimension", "dimension_label", "group", "records", "record_count", "upstream_total"},
			Properties: map[string]interface{}{
				"outcome":           enumProp("string", "Machine-readable verdict: ok (records returned), empty (the upstream answered and this dimension has no record), no_match (no company matched the name), ambiguous (several companies matched; pick one from candidates and re-query with its entid)", "ok", "empty", "no_match", "ambiguous"),
				"dimension":         enumProp("string", "Dimension code that was queried, or due_diligence when the whole plan was fetched", companyPlanValues()...),
				"dimension_label":   scalarProp("string", "Chinese name of the dimension, e.g. 企业股东信息"),
				"group":             enumProp("string", "basic (registration data), risk (enforcement, penalty and abnormal-operation data), or profile for a due_diligence plan", "basic", "risk", "profile"),
				"keyword":           scalarProp("string", "Company name that was searched; absent when the caller passed an entid"),
				"entid":             scalarProp("string", "Resolved subject id. Pass it back to query another dimension of the same company without searching again"),
				"company_name":      scalarProp("string", "Registered full name of the resolved company; it can be absent when the upstream payload for this dimension does not carry it"),
				"records":           arrayProp("Records for this dimension, verbatim from the upstream. Field names differ per dimension and no field is guaranteed", map[string]interface{}{"type": "object"}),
				"record_count":      scalarProp("integer", "Number of records in this response. The upstream returns a dimension in one shot, so this is the whole set for that dimension, not a page"),
				"upstream_total":    scalarProp("integer", "The upstream total_count for this dimension. For a dimension the upstream returns as a single object (B1) this can be 0 while record_count is 1; that is the upstream field, not a discrepancy"),
				"records_truncated": scalarProp("boolean", "True when the upstream holds more records than it returned: one dimension answers with at most 5 rows and paging is not supported, so read upstream_total for the real count"),
				"candidates":        arrayProp("Companies the fuzzy search matched; present for ambiguous and no_match. Each entry has entid, name, status, data_type and logo", companyCandidateSchema()),
				"dimensions":        arrayProp("Only in due_diligence mode: one entry per dimension in plan order, each shaped like this same result object", map[string]interface{}{"type": "object"}),
				"failures":          arrayProp("Only in due_diligence mode: dimensions that individually failed, each with dimension, dimension_label, outcome and reason. The dimensions that did answer are still in dimensions", map[string]interface{}{"type": "object"}),
				"key_id":            scalarProp("string", "Which configured credential slot answered (fengniao#0 is the primary api_key). It identifies the slot, never the secret"),
			},
		},
	}
}

// companyPlanValues 是 dimension 参数的全部取值：11 个维度加尽调方案。
func companyPlanValues() []string {
	return append(fengniao.DimensionVersions(), fengniao.ProfileDueDiligence)
}

func (s *CompanySkill) IsEnabled() bool { return true }

// companyCandidateSchema 描述候选主体。候选里必须有 entid，否则调用方无法在
// ambiguous 之后把主体定下来。
func companyCandidateSchema() map[string]interface{} {
	return objectProp(
		"One company the fuzzy search matched",
		[]string{"entid", "name"},
		map[string]interface{}{
			"entid":      scalarProp("string", "Subject id to pass back as entid"),
			"name":       scalarProp("string", "Registered full company name"),
			"status":     scalarProp("string", "Business status as the upstream reports it, e.g. 在营/注销"),
			"data_type":  scalarProp("string", "Upstream result type, e.g. company_basic"),
			"logo":       scalarProp("string", "Logo URL returned by the upstream search"),
			"match_type": scalarProp("string", "Which upstream field matched: 公司名称 means the company itself matched by name, while 股东 and similar mean the keyword landed on a related field, so the candidate is not a same-named company"),
		})
}

// companyDimensionNotes 把维度表的版本号、中文名与上游已写明的字段拼成一句说明，
// 这样参数描述和维度表不会各写一份。
func companyDimensionNotes() string {
	parts := make([]string, 0, len(fengniao.AllDimensions()))
	for _, dimension := range fengniao.AllDimensions() {
		parts = append(parts, fmt.Sprintf("%s %s (%s)", dimension.Version, dimension.Label, dimension.Notes))
	}
	return strings.Join(parts, "; ")
}
