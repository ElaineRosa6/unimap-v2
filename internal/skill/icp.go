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
			Type:        "object",
			Description: "Per-type groups of filing records with the search keyword, page and total count; types that did not have a filing carry the upstream's reason in their group error, and one failing type never fails the others",
		},
	}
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
