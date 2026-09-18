package skill

import (
	"context"
	"fmt"

	"github.com/ElaineRosa6/unimap-v2/internal/icp"
)

// ICPSearcher 是技能需要的 ICP 客户端视图，便于用假客户端测试技能本身。
type ICPSearcher interface {
	Search(ctx context.Context, keyword string, types []string, page, pageSize int) (*icp.SearchResult, error)
}

// ICPSkill 查工信部备案。上游的八种类型与关键词形态都写在工具说明里：
// 模型不知道 mapp 是小程序、不知道同一个 search 既能填域名也能填公司名，
// 就会只查 web 一种类型。
type ICPSkill struct {
	searcher ICPSearcher
}

func NewICPSkill(searcher ICPSearcher) *ICPSkill {
	return &ICPSkill{searcher: searcher}
}

func (s *ICPSkill) Name() string {
	return "query_icp"
}

func (s *ICPSkill) Description() string {
	return "Query China ICP filing records. Search by domain, company name or filing licence number; types are web (website), app, mapp (mini program), kapp (quick app), and bweb/bapp/bmapp/bkapp for the violation lists. Omit types to use the configured default. Results are grouped per type and one failing type does not fail the others"
}

func (s *ICPSkill) Version() string {
	return "2.0.0"
}

func (s *ICPSkill) Execute(ctx context.Context, params map[string]interface{}) (interface{}, error) {
	keyword := paramString(params, "search")
	if keyword == "" {
		return nil, ErrMissingParameter("search")
	}
	if s.searcher == nil {
		return nil, ErrICPQueryFailed(icp.ErrNotConfigured)
	}

	// 分页归一化与结果整形都在客户端里，技能不再自己拼一遍响应，否则
	// 技能和 HTTP 接口会各写一份、各自漂移。单类型失败在客户端的返回值里
	// 已经分开记着，走到这里的 err 是整次调用没发出去（参数、上游不可达）。
	result, err := s.searcher.Search(ctx, keyword, paramStringSlice(params, "types"), paramInt(params, "page", 1), paramInt(params, "page_size", icp.DefaultPageSize))
	if err != nil {
		return nil, ErrICPQueryFailed(err)
	}
	return result, nil
}

func (s *ICPSkill) GetSchema() SkillSchema {
	return SkillSchema{
		Name:        "query_icp",
		Description: "Query China ICP filing records. Search by domain, company name or filing licence number; types are web (website), app, mapp (mini program), kapp (quick app), and bweb/bapp/bmapp/bkapp for the violation lists. Omit types to use the configured default. Results are grouped per type and one failing type does not fail the others",
		Parameters: []ParameterSchema{
			{
				Name:        "search",
				Type:        "string",
				Description: "Domain, company name or filing licence number, e.g. example.com, 腾讯, or 京ICP证030173号",
				Required:    true,
				MinLength:   1,
			},
			{
				Name:        "types",
				Type:        "array",
				Description: "Filing types to query: web (网站), app (APP), mapp (小程序), kapp (快应用), and bweb/bapp/bmapp/bkapp for the violation lists. Omit to use the configured default type",
				Required:    false,
				ItemsType:   "string",
			},
			{
				Name:        "page",
				Type:        "integer",
				Description: "Result page per type, starting at 1",
				Required:    false,
				Default:     1,
			},
			{
				Name:        "page_size",
				Type:        "integer",
				Description: fmt.Sprintf("Records per type per page, maximum %d", icp.MaxPageSize),
				Required:    false,
				Default:     icp.DefaultPageSize,
			},
		},
		Returns: ReturnSchema{
			Type: "object",
			Description: "Per-type groups of filing records for one keyword. Empty is a normal answer: a group with zero records and no error means that type has no matching filing, and reporting it as an error would be wrong. A group whose upstream query failed carries the upstream's original reason in its error and never affects the other groups — the eight types are queried independently, so partial success is expected rather than exceptional. Field evidence comes from probing a real ICP_Query service: web returns domain, while app/mapp/kapp return serviceName + serviceType and no domain at all, so a domain keyword cannot match an app filing. The four violation types (bweb/bapp/bmapp/bkapp) returned no rows for the keywords tried and their fields are NOT verified — report those empty groups as \"no data returned\", never as \"no violation exists\".",
			Required:    []string{"search", "page", "page_size", "total", "groups"},
			Properties: map[string]interface{}{
				"search":    scalarProp("string", "Echo of the keyword that was queried"),
				"page":      scalarProp("integer", "Page index, applied per type"),
				"page_size": scalarProp("integer", "Records requested per type"),
				"total":     scalarProp("integer", "Sum of the group totals"),
				"groups":    arrayProp("One entry per queried type, in a stable order", icpGroupSchema()),
			},
		},
	}
}

// icpTypeNames 直接取自客户端定义的类型表，避免 schema 里的枚举和实现漂移。
func icpTypeNames() []string {
	types := icp.AllTypes()
	names := make([]string, 0, len(types))
	for _, queryType := range types {
		names = append(names, string(queryType))
	}
	return names
}

func icpGroupSchema() map[string]interface{} {
	return objectProp(
		"One queried type. An empty results array with no error is a definitive 'no match'; an error means this type alone could not be answered",
		[]string{"type", "label", "total", "results"},
		map[string]interface{}{
			"type": map[string]interface{}{
				"type":        "string",
				"description": "Filing type",
				"enum":        icpTypeNames(),
			},
			"label":   scalarProp("string", "Human-readable type name as returned by the service"),
			"total":   scalarProp("integer", "Records the upstream reports for this type"),
			"results": arrayProp("Filing records for this type; empty when the type matched nothing", icpRecordSchema()),
			"error":   scalarProp("string", "Upstream reason when this type failed; absent on success and on an empty-but-successful group"),
		})
}

// icpRecordSchema 的每个字段都标注了实测来源：probe 只覆盖 web / app / mapp /
// kapp，其余标注为未观察到，避免调用方把"契约里有"当成"一定会有"。
func icpRecordSchema() map[string]interface{} {
	return objectProp(
		"One filing record. The upstream returns different fields per type, so no field is guaranteed",
		nil,
		map[string]interface{}{
			"domain":           scalarProp("string", "Website domain. Returned by web only (observed); an app/mapp/kapp filing has no domain"),
			"serviceName":      scalarProp("string", "Application or mini-program name. Returned by app/mapp/kapp (observed)"),
			"serviceType":      scalarProp("integer", "Upstream service-type code for app/mapp/kapp (observed). Kept verbatim: the upstream does not publish the mapping"),
			"licence":          scalarProp("string", "Not observed for any type; kept because the upstream payload defines it"),
			"serviceLicence":   scalarProp("string", "Service-level licence number, e.g. 粤B2-20090059-5 (observed for web/app/mapp/kapp)"),
			"mainLicence":      scalarProp("string", "Company-level licence number (observed for web/app/mapp/kapp)"),
			"unitName":         scalarProp("string", "Filing entity name (observed for web/app/mapp/kapp)"),
			"natureName":       scalarProp("string", "Entity nature, e.g. 企业 (observed for web/app/mapp/kapp)"),
			"cityName":         scalarProp("string", "Not observed for any type; kept because the upstream payload defines it"),
			"contentTypeName":  scalarProp("string", "Content category (observed for web/app/mapp/kapp, often empty)"),
			"limitAccess":      scalarProp("string", "Access-restriction note (observed for web only)"),
			"updateRecord":     scalarProp("string", "Not observed for any type; kept because the upstream payload defines it"),
			"updateRecordTime": scalarProp("string", "Last update time exactly as the upstream reports it (observed for web/app/mapp/kapp)"),
		})
}

func (s *ICPSkill) IsEnabled() bool {
	return true
}

// paramString/paramInt/paramStringSlice 是新增技能用的取值助手。QuerySkill、
// QuotaSkill、EngineSkill 各自带了一份同样的方法；这三份是给新技能用的，
// 后续可以逐步收敛。
func paramString(params map[string]interface{}, key string) string {
	value, _ := params[key].(string)
	return value
}

func paramInt(params map[string]interface{}, key string, fallback int) int {
	switch value := params[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	default:
		return fallback
	}
}

func paramStringSlice(params map[string]interface{}, key string) []string {
	switch value := params[key].(type) {
	case []string:
		return value
	case []interface{}:
		result := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}
