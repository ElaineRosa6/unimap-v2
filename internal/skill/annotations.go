package skill

import "sort"

// ToolAnnotation 是技能层面的行为声明，和具体传输无关。
//
// 为什么放在 skill 包而不是 mcpserver 包：只读/破坏性是技能自己的属性，不是
// MCP 的属性。放在传输层就等于每多一条通道（MCP、REST、CLI）都要再写一遍，
// 迟早各说各话。MCP 适配器只负责把它翻译成 mcp.ToolAnnotations。
type ToolAnnotation struct {
	// ReadOnly 表示执行不会改变本机或上游的状态（查询、读取、解析、自检）。
	ReadOnly bool
	// Destructive 表示执行可能覆盖或删除已有数据。只有 ReadOnly=false 时有意义。
	Destructive bool
	// Idempotent 表示同样的参数重复执行不会产生额外效果。
	Idempotent bool
	// OpenWorld 表示会与外部实体交互（搜索引擎、第三方 API、目标站点）。
	// 默认按"会"处理：宁可让客户端多问一句。
	OpenWorld bool
	// Note 是给人和调用方看的一句中文说明；MCP 的 title 用它。
	Note string
}

// toolAnnotations 是全部已注册技能的行为声明。
//
// 维护约定：新增技能必须在这里登记，否则 annotations_test.go 里的覆盖率
// 测试会失败。这条比"记得改"可靠——漏登记等于客户端拿不到只读提示，而
// 被自动审批策略拦下的调用不会自己报出原因（见 self_check 的 host.tool_approval）。
var toolAnnotations = map[string]ToolAnnotation{
	"query_assets": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "按引擎语法查询资产（只读，消耗上游额度）",
	},
	"check_quota": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "查引擎配额与认证状态",
	},
	"get_engine_info": {
		ReadOnly: true, Idempotent: true, OpenWorld: false,
		Note: "引擎语法速查表（纯静态）",
	},
	"query_icp": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "ICP 备案查询",
	},
	"check_reachability": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "域名可达性验证（会向目标发起 HTTP/DNS 请求）",
	},
	"query_company": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "企业工商与风险数据",
	},
	"fetch_company_page": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "爱企查详情页渲染抓取（走本机已登录浏览器）",
	},
	"parse_company_search": {
		ReadOnly: true, Idempotent: true, OpenWorld: false,
		Note: "解析调用方抓回的搜索页（本工具不发请求）",
	},
	"list_dorks": {
		ReadOnly: true, Idempotent: true, OpenWorld: false,
		Note: "dork 语料（纯静态，服务端不发搜索请求）",
	},
	"search_github": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "GitHub 五通道搜索",
	},
	"github_rate_limit": {
		ReadOnly: true, Idempotent: true, OpenWorld: true,
		Note: "GitHub 逐桶额度",
	},
	"self_check": {
		ReadOnly: true, Idempotent: true, OpenWorld: false,
		Note: "宿主/服务/上游三层能力自检（只做本地检查，不发请求）",
	},
	// 以下两条不是只读：一条写盘，一条会向第三方披露种子域名。
	"record_search_evidence": {
		ReadOnly: false, Destructive: false, Idempotent: true, OpenWorld: false,
		Note: "线索回填入库（按 URL 去重，只追加不覆盖）",
	},
	"expand_entity": {
		ReadOnly: false, Destructive: false, Idempotent: false, OpenWorld: true,
		Note: "实体扩展工作流：会把种子域名披露给 ICP 与测绘引擎上游",
	},
}

// AnnotationsFor 返回技能的行为声明。
//
// 第二个返回值说明是否登记过：未登记不等于"默认只读"，而是"未知"，调用方
// 应当保守处理（按需要审批处理），而不是当成安全工具自动放行。
func AnnotationsFor(name string) (ToolAnnotation, bool) {
	annotation, ok := toolAnnotations[name]
	return annotation, ok
}

// AnnotatedSkillNames 返回已登记的技能名（排序），供覆盖率测试与文档使用。
func AnnotatedSkillNames() []string {
	names := make([]string, 0, len(toolAnnotations))
	for name := range toolAnnotations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
