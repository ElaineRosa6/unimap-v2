// Package dork 提供按用途分组的 dork 语料与渲染规则。
//
// 语料全部是本项目自己写的参数化模板，没有从公开清单（GHDB / Exploit-DB、GitDorker
// 的 alldorks.txt 等）拷贝条目——那些清单的许可没有核实过，出处链接写在
// docs/USAGE_GUIDE.md 里，要用的人自己去取。
//
// 本包不联网、不调用任何搜索引擎，也不代表本服务会去执行这些查询：执行由调用方
// 自己的搜索能力完成（AI 客户端的 websearch，或调用方加装的搜索类 MCP），命中的
// 结果通过 internal/evidence 的回填契约交回来。
package dork

import (
	"errors"
	"fmt"
	"strings"
)

// Group 是语料的用途分组。分组名是稳定标识：报告、过滤与文档都引用它。
type Group string

const (
	// GroupLogin 是登录入口：VPN、邮箱、后台、SSO 这类需要登录的页面。
	GroupLogin Group = "login"
	// GroupDirectory 是目录列表：Web 服务器开着目录索引，把文件树直接暴露出来。
	GroupDirectory Group = "directory"
	// GroupConfig 是配置文件：环境变量、备份、构建配置里常有连接串与口令。
	GroupConfig Group = "config"
	// GroupAPI 是 API 端点：Swagger / OpenAPI / GraphQL 描述文件与接口路径。
	GroupAPI Group = "api"
	// GroupCredentials 是暴露的凭据：直接可用的密钥、证书与含口令的日志。
	GroupCredentials Group = "credentials"
	// GroupGitHubSecrets 是代码仓库里误提交的凭据文件（GitHub 代码搜索通道）。
	GroupGitHubSecrets Group = "github_secrets"
	// GroupTargeted 是定向查询：目标不是品牌词或单位名，而是已经发现的具体资产
	// （某个主机名、某条 URL、证书里的名字）。泛词带回来的是同名无关站点。
	GroupTargeted Group = "targeted"
)

// Channel 是执行这条模板的通道：网页搜索，还是 GitHub 代码搜索。
type Channel string

const (
	// ChannelWeb 是调用方自己的网页搜索能力。
	ChannelWeb Channel = "web"
	// ChannelGitHub 是 GitHub 代码搜索（必须鉴权）。
	ChannelGitHub Channel = "github"
)

// Operator 是一条模板依赖的搜索算子。
//
// 声明它的目的是让"这条查询依赖某个算子、而后端可能根本不认这个算子"这件事出现
// 在下发结果里，而不是只写在说明里：算子被忽略时查询会静默退化成关键词匹配，或者
// 被后端拦成空结果，两种情况都不会报错。各后端实测支持度见
// docs/WEBSEARCH_OPERATORS.md。
type Operator string

const (
	// OperatorSite 把结果限制在某个站点内。
	OperatorSite Operator = "site:"
	// OperatorExcludeSite 把某个站点排除掉。
	OperatorExcludeSite Operator = "-site:"
	// OperatorInURL 要求 URL 里出现某个词。
	OperatorInURL Operator = "inurl:"
	// OperatorInTitle 要求页面标题里出现某个词。
	OperatorInTitle Operator = "intitle:"
	// OperatorInText 要求正文里出现某个词。
	OperatorInText Operator = "intext:"
	// OperatorFileType 按文件类型过滤；后端各自支持的类型集合不一样，不在集合里的
	// 取值通常不是"没结果"，而是整个查询被判废。
	OperatorFileType Operator = "filetype:"
	// OperatorPhrase 是引号短语，要求精确匹配整串。
	OperatorPhrase Operator = `""`
	// OperatorOrg 是 GitHub 代码搜索的组织维度。
	OperatorOrg Operator = "org:"
	// OperatorPath 是 GitHub 代码搜索的路径维度。
	OperatorPath Operator = "path:"
	// OperatorFilename 是 GitHub 代码搜索的文件名维度。
	OperatorFilename Operator = "filename:"
)

// operatorTokens 是可以在查询语句里逐字出现的算子，按"长的在前"排列：
// -site: 必须早于 site:，否则排除算子会被当成包含算子数出来。
var operatorTokens = []Operator{
	OperatorExcludeSite, OperatorSite, OperatorInURL, OperatorInTitle,
	OperatorInText, OperatorFileType, OperatorOrg, OperatorPath, OperatorFilename,
}

// Operators 返回全部算子，供报告与文档枚举。
func Operators() []string {
	names := make([]string, 0, len(operatorTokens)+1)
	for _, operator := range operatorTokens {
		names = append(names, string(operator))
	}
	return append(names, string(OperatorPhrase))
}

// detectOperators 数出一条查询语句里实际出现的算子。
func detectOperators(query string) map[Operator]bool {
	detected := make(map[Operator]bool, len(operatorTokens)+1)
	remaining := query
	if strings.Contains(remaining, string(OperatorExcludeSite)) {
		detected[OperatorExcludeSite] = true
		remaining = strings.ReplaceAll(remaining, string(OperatorExcludeSite), " ")
	}
	for _, operator := range operatorTokens {
		if strings.Contains(remaining, string(operator)) {
			detected[operator] = true
		}
	}
	if strings.Contains(query, `"`) {
		detected[OperatorPhrase] = true
	}
	return detected
}

// Placeholder 是模板里唯一允许的占位符，渲染时替换成目标：网页通道是域名，GitHub
// 通道是组织名或用户名。
//
// 每条模板都必须含它，Validate 会强制检查——这是"仓库里只有我们自己写的参数化
// 模板、没有整份拷进来的静态 dork 清单"的机械保证。
const Placeholder = "{target}"

// Template 是一条查询模板。
type Template struct {
	ID      string  `json:"id"`
	Group   Group   `json:"group"`
	Channel Channel `json:"channel"`
	// Query 是交给调用方执行的查询语句，含 Placeholder。
	Query string `json:"query"`
	// Operators 是这条查询依赖的搜索算子。Validate 强制声明与实际出现的算子完全
	// 一致，少声明一个就是把"这个算子不被支持时查询已经失真"藏起来。
	Operators []Operator `json:"operators"`
	// Note 说这条查询找什么、命中意味着什么。
	Note string `json:"note"`
}

// groupMeta 是分组的展示名与用途；报告里给的是这一份，不给裸的分组名。
type groupMeta struct {
	title   string
	purpose string
}

var groupMetaByName = map[Group]groupMeta{
	GroupLogin:         {title: "登录入口", purpose: "VPN、邮箱、后台、SSO 这类登录页；路径与标题有固定特征，命中后先确认是不是登录页"},
	GroupDirectory:     {title: "目录列表", purpose: "Web 服务器开着目录索引，直接把文件树暴露出来"},
	GroupConfig:        {title: "配置文件", purpose: "环境变量、备份与构建配置里常有连接串、口令与内部地址"},
	GroupAPI:           {title: "API 端点", purpose: "Swagger / OpenAPI / GraphQL 描述文件与接口路径"},
	GroupCredentials:   {title: "暴露的凭据", purpose: "落到公网上的密钥、证书与含口令的日志，命中即按泄露处置"},
	GroupGitHubSecrets: {title: "GitHub secrets", purpose: "代码仓库里误提交的凭据文件；走 GitHub 代码搜索通道，必须带凭据，且只搜默认分支"},
	GroupTargeted:      {title: "定向查询", purpose: "针对已经发现的具体资产（主机名、URL、证书里的名字）做精确检索；同一批模板换成品牌词或单位名就会退化成同名无关站点的泛搜"},
}

// groupOrder 固定报告里的分组顺序，也让"分组齐全"这件事可判定。
var groupOrder = []Group{
	GroupLogin, GroupDirectory, GroupConfig, GroupAPI, GroupCredentials, GroupGitHubSecrets,
	GroupTargeted,
}

// Groups 按固定顺序返回全部分组。
func Groups() []Group { return append([]Group(nil), groupOrder...) }

// GroupTitle 返回分组的中文展示名；未知分组返回空串。
func GroupTitle(group Group) string { return groupMetaByName[group].title }

// GroupPurpose 返回这个分组找什么；未知分组返回空串。
func GroupPurpose(group Group) string { return groupMetaByName[group].purpose }

// ParseGroup 把调用方给的字符串翻成分组；未知分组返回错误并列出可用值。
func ParseGroup(raw string) (Group, error) {
	group := Group(strings.TrimSpace(raw))
	if _, ok := groupMetaByName[group]; !ok {
		return "", fmt.Errorf("unknown group %q: known groups are %s", raw, strings.Join(groupNames(), ", "))
	}
	return group, nil
}

func groupNames() []string {
	names := make([]string, 0, len(groupOrder))
	for _, group := range groupOrder {
		names = append(names, string(group))
	}
	return names
}

// DefaultCorpus 返回内置语料。顺序固定：报告、过滤与测试都按它比对。
//
// 语料按"用途"分组，不按搜索引擎分组——搜索后端可能换（不同 AI 客户端的
// websearch 能力不一样），用途不会变。
func DefaultCorpus() []Template {
	return []Template{
		// ------------------------------------------------------------ 登录入口
		{
			ID: "web-login-admin-path", Group: GroupLogin, Channel: ChannelWeb,
			Query:     `site:{target} inurl:admin`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "后台的常见路径；命中后先确认是登录页还是已登录的界面。操作符不被后端支持时会退化成关键词匹配，宁多勿漏",
		},
		{
			ID: "web-login-cn-title", Group: GroupLogin, Channel: ChannelWeb,
			Query:     `site:{target} intitle:登录`,
			Operators: []Operator{OperatorSite, OperatorInTitle},
			Note:      "中文登录页；标题里的“登录”比 URL 更可靠，也能命中改了路径的入口",
		},
		{
			ID: "web-login-sso", Group: GroupLogin, Channel: ChannelWeb,
			Query:     `site:{target} inurl:sso`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "单点登录跳转；命中的域名往往就是身份服务本身，价值高于单个业务后台",
		},
		{
			ID: "web-login-signin", Group: GroupLogin, Channel: ChannelWeb,
			Query:     `site:{target} inurl:signin`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "英文登录页路径；与 inurl:admin 互补，覆盖非中文站",
		},

		// ------------------------------------------------------------ 目录列表
		{
			ID: "web-dir-index-title", Group: GroupDirectory, Channel: ChannelWeb,
			Query:     `site:{target} intitle:"Index of /"`,
			Operators: []Operator{OperatorSite, OperatorInTitle, OperatorPhrase},
			Note:      "Apache/Nginx 目录索引的标题特征；命中即能直接浏览文件树，先看有没有备份与配置",
		},
		{
			ID: "web-dir-parent-directory", Group: GroupDirectory, Channel: ChannelWeb,
			Query:     `site:{target} "Parent Directory"`,
			Operators: []Operator{OperatorSite, OperatorPhrase},
			Note:      "目录索引页面自带的链接文字；比标题特征更宽，能覆盖被改过标题的服务器",
		},
		{
			ID: "web-dir-uploads", Group: GroupDirectory, Channel: ChannelWeb,
			Query:     `site:{target} inurl:/uploads/ intitle:"Index of"`,
			Operators: []Operator{OperatorSite, OperatorInURL, OperatorInTitle, OperatorPhrase},
			Note:      "上传目录开着索引；这类目录常见用户上传内容与临时文件",
		},

		// ------------------------------------------------------------ 配置文件
		{
			ID: "web-config-env", Group: GroupConfig, Channel: ChannelWeb,
			Query:     `site:{target} filetype:env`,
			Operators: []Operator{OperatorSite, OperatorFileType},
			Note:      "环境变量文件被直接放到站点上；命中即视为泄露，里面的连接串与口令要按已泄露处理",
		},
		{
			ID: "web-config-backup", Group: GroupConfig, Channel: ChannelWeb,
			Query:     `site:{target} filetype:bak`,
			Operators: []Operator{OperatorSite, OperatorFileType},
			Note:      "编辑器备份文件；源码与配置都可能在里面，注意它通常是历史版本",
		},
		{
			ID: "web-config-yaml-password", Group: GroupConfig, Channel: ChannelWeb,
			Query:     `site:{target} filetype:yml intext:"password"`,
			Operators: []Operator{OperatorSite, OperatorFileType, OperatorInText, OperatorPhrase},
			Note:      "YAML 配置里出现口令字段；命中后要看明文还是引用环境的占位",
		},
		{
			ID: "web-config-git-config", Group: GroupConfig, Channel: ChannelWeb,
			Query:     `site:{target} inurl:.git/config`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "Git 配置目录被暴露；除了这个文件本身，还要顺着判断整个 .git 目录能不能拉下来",
		},
		{
			ID: "gh-config-yaml-path", Group: GroupConfig, Channel: ChannelGitHub,
			Query:     `org:{target} path:config filename:.yml`,
			Operators: []Operator{OperatorOrg, OperatorPath, OperatorFilename},
			Note:      "仓库里的配置目录；GitHub 只看默认分支，历史版本要另外用提交搜索去找",
		},

		// ------------------------------------------------------------ API 端点
		{
			ID: "web-api-swagger", Group: GroupAPI, Channel: ChannelWeb,
			Query:     `site:{target} inurl:swagger`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "Swagger UI；拿到描述文件等于拿到全部接口与参数名",
		},
		{
			ID: "web-api-openapi-json", Group: GroupAPI, Channel: ChannelWeb,
			Query:     `site:{target} filetype:json inurl:openapi`,
			Operators: []Operator{OperatorSite, OperatorFileType, OperatorInURL},
			Note:      "OpenAPI 描述文件；比 UI 更适合直接读，注意区分 v2 与 v3 的路径写法",
		},
		{
			ID: "web-api-graphql", Group: GroupAPI, Channel: ChannelWeb,
			Query:     `site:{target} inurl:graphql`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "GraphQL 端点；命中后先用内省查询确认是否开放（这一步属于后续验证，不在本次搜索里）",
		},
		{
			ID: "web-api-versioned-path", Group: GroupAPI, Channel: ChannelWeb,
			Query:     `site:{target} inurl:/api/v`,
			Operators: []Operator{OperatorSite, OperatorInURL},
			Note:      "带版本号的接口路径；用来找绕开前端的直连接口",
		},

		// ------------------------------------------------------------ 暴露的凭据
		{
			ID: "web-cred-private-key", Group: GroupCredentials, Channel: ChannelWeb,
			Query:     `site:{target} intext:"BEGIN PRIVATE KEY"`,
			Operators: []Operator{OperatorSite, OperatorInText, OperatorPhrase},
			Note:      "私钥正文；命中即按泄露处置，先确认是不是测试密钥",
		},
		{
			ID: "web-cred-log-password", Group: GroupCredentials, Channel: ChannelWeb,
			Query:     `site:{target} filetype:log intext:"password"`,
			Operators: []Operator{OperatorSite, OperatorFileType, OperatorInText, OperatorPhrase},
			Note:      "日志文件里带口令字段；日志还可能暴露内部主机名与调用方",
		},
		{
			ID: "web-cred-txt-token", Group: GroupCredentials, Channel: ChannelWeb,
			Query:     `site:{target} filetype:txt intext:"token"`,
			Operators: []Operator{OperatorSite, OperatorFileType, OperatorInText, OperatorPhrase},
			Note:      "纯文本里的令牌字段；命中后先判断是示例值还是真值",
		},

		// ------------------------------------------------------------ GitHub secrets
		{
			ID: "gh-env-file", Group: GroupGitHubSecrets, Channel: ChannelGitHub,
			Query:     `org:{target} filename:.env`,
			Operators: []Operator{OperatorOrg, OperatorFilename},
			Note:      "误提交的环境变量文件；这是最常见的一类，命中后按泄露处置",
		},
		{
			ID: "gh-ssh-private-key", Group: GroupGitHubSecrets, Channel: ChannelGitHub,
			Query:     `org:{target} filename:id_rsa`,
			Operators: []Operator{OperatorOrg, OperatorFilename},
			Note:      "私钥文件；同名文件里也可能有公钥，要按内容判断",
		},
		{
			ID: "gh-npmrc", Group: GroupGitHubSecrets, Channel: ChannelGitHub,
			Query:     `org:{target} filename:.npmrc`,
			Operators: []Operator{OperatorOrg, OperatorFilename},
			Note:      "包管理器的认证文件，常含发布令牌",
		},
		{
			ID: "gh-aws-credentials", Group: GroupGitHubSecrets, Channel: ChannelGitHub,
			Query:     `org:{target} path:aws filename:credentials`,
			Operators: []Operator{OperatorOrg, OperatorPath, OperatorFilename},
			Note:      "AWS 凭据文件；命中后要确认这对密钥还有没有效（这一步属于后续验证）",
		},
		{
			ID: "gh-aws-access-key-id", Group: GroupGitHubSecrets, Channel: ChannelGitHub,
			Query:     `org:{target} "AKIA"`,
			Operators: []Operator{OperatorOrg, OperatorPhrase},
			Note:      "AWS 访问密钥 ID 的固定前缀；噪音大，用于补漏而不是主力",
		},
		{
			ID: "gh-terraform-state", Group: GroupGitHubSecrets, Channel: ChannelGitHub,
			Query:     `org:{target} filename:terraform.tfstate`,
			Operators: []Operator{OperatorOrg, OperatorFilename},
			Note:      "Terraform 状态文件；里面常有明文资源属性与密钥",
		},

		// ------------------------------------------------------------ 定向查询
		// 这一组的 {target} 渲染成"已经发现的具体资产"：主机名、URL、证书里的名字。
		//
		// 每条 web 模板都带引号精确串做锚点，这是有意的：算子被后端丢掉时，查询会
		// 退化成"精确串 + 几个关键词"，仍然指向同一个资产；而只靠算子的写法（site:
		// 开头、inurl:、intext:）在被丢掉时会退回泛搜，或者直接被后端拦成空结果。
		// 实测矩阵见 docs/WEBSEARCH_OPERATORS.md。
		{
			ID: "web-targeted-host-exact", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" -site:{target}`,
			Operators: []Operator{OperatorPhrase, OperatorExcludeSite},
			Note:      "把主机名当精确串，找第三方站点上的引用：配置样例、工单、粘贴站、证书透明度页面。命中说明这个主机名在别处被写下来过，不说明它的归属；换成单位名或品牌词就会退化成同名泛搜",
		},
		{
			ID: "web-targeted-host-index", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" login`,
			Operators: []Operator{OperatorPhrase},
			Note:      "这个主机名与登录入口同时出现；只用引号精确串，任何后端都能跑",
		},
		{
			ID: "web-targeted-host-index-cn", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" 登录`,
			Operators: []Operator{OperatorPhrase},
			Note:      "同上，用中文标题词；与英文那条互补，覆盖中文站",
		},
		{
			ID: "web-targeted-host-api", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" api`,
			Operators: []Operator{OperatorPhrase},
			Note:      "这个主机上被索引到的接口相关页面；命中的多是文档或调试页",
		},
		{
			ID: "web-targeted-host-scoped", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" login site:{target}`,
			Operators: []Operator{OperatorPhrase, OperatorSite},
			Note:      "把范围收在这个主机上的版本。site: 在部分后端上是抖动的（同一条查询时好时坏），所以它必须和引号锚点一起用：site: 被丢掉时查询仍然指向同一个主机名",
		},
		{
			ID: "web-targeted-host-doc", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" filetype:pdf`,
			Operators: []Operator{OperatorPhrase, OperatorFileType},
			Note:      "公开文档里提到这个主机；常用于找内部手册、评审报告与拓扑图。filetype: 的取值要落在后端支持的集合里，不在集合里通常整个查询被判废",
		},
		{
			ID: "web-targeted-host-secret", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" "password"`,
			Operators: []Operator{OperatorPhrase},
			Note:      "这个主机名与口令字段同时出现的页面；命中不等于口令有效，先确认是不是样例值",
		},
		{
			ID: "web-targeted-host-key", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" "BEGIN PRIVATE KEY"`,
			Operators: []Operator{OperatorPhrase},
			Note:      "这个主机名与私钥正文同时出现；命中即按泄露处置，先确认是不是测试密钥",
		},
		{
			ID: "web-targeted-host-index-of", Group: GroupTargeted, Channel: ChannelWeb,
			Query:     `"{target}" "Index of /"`,
			Operators: []Operator{OperatorPhrase},
			Note:      "这个主机或路径的目录索引页；两条都用引号精确串，不依赖 inurl: / intitle:，所以在会忽略这些算子的后端上仍然成立",
		},
		{
			ID: "gh-targeted-exact", Group: GroupTargeted, Channel: ChannelGitHub,
			Query:     `"{target}"`,
			Operators: []Operator{OperatorPhrase},
			Note:      "在公开代码里搜这个主机名 / 证书名 / 内部路径的精确串；不预设归属，所以比 org: 查询更容易找到别人仓库里的引用。GitHub 代码搜索必须鉴权，只看默认分支",
		},
	}
}

// Validate 检查一份语料是否自洽：ID 唯一、分组已知、通道已知、每条都含且只含
// 允许的占位符、Note 非空。DefaultCorpus 必须过这一关（有测试固定）。
func Validate(templates []Template) error {
	seen := make(map[string]bool, len(templates))
	for index, template := range templates {
		if strings.TrimSpace(template.ID) == "" {
			return fmt.Errorf("template #%d has an empty id", index)
		}
		if seen[template.ID] {
			return fmt.Errorf("template id %q is duplicated", template.ID)
		}
		seen[template.ID] = true
		if _, ok := groupMetaByName[template.Group]; !ok {
			return fmt.Errorf("template %q has unknown group %q", template.ID, template.Group)
		}
		if template.Channel != ChannelWeb && template.Channel != ChannelGitHub {
			return fmt.Errorf("template %q has unknown channel %q", template.ID, template.Channel)
		}
		if !strings.Contains(template.Query, Placeholder) {
			return fmt.Errorf("template %q must contain %s: only parameterised templates we wrote ourselves are kept in the repository", template.ID, Placeholder)
		}
		if err := checkPlaceholders(template.Query); err != nil {
			return fmt.Errorf("template %q: %w", template.ID, err)
		}
		if err := checkOperators(template); err != nil {
			return fmt.Errorf("template %q: %w", template.ID, err)
		}
		if strings.TrimSpace(template.Note) == "" {
			return fmt.Errorf("template %q has an empty note", template.ID)
		}
	}
	return nil
}

// checkPlaceholders 保证花括号成对，且里面只出现 Placeholder 这一个名字。
func checkPlaceholders(query string) error {
	for index := 0; index < len(query); index++ {
		switch query[index] {
		case '{':
			end := strings.IndexByte(query[index:], '}')
			if end < 0 {
				return errors.New("unbalanced '{' in query template")
			}
			placeholder := query[index : index+end+1]
			if placeholder != Placeholder {
				return fmt.Errorf("unknown placeholder %s: only %s is allowed", placeholder, Placeholder)
			}
			index += end
		case '}':
			return errors.New("unbalanced '}' in query template")
		}
	}
	return nil
}

// checkOperators 强制"声明的算子"与"查询里实际出现的算子"完全一致。
//
// 少声明一个算子，调用方就看不到这条查询在算子不被支持时会静默失真；多声明一个，
// 就是把风险安在一条其实很稳的查询上。两个方向都要挡住。
func checkOperators(template Template) error {
	declared := make(map[Operator]bool, len(template.Operators))
	for _, operator := range template.Operators {
		if !isKnownOperator(operator) {
			return fmt.Errorf("unknown operator %q in operators", operator)
		}
		if declared[operator] {
			return fmt.Errorf("operator %s is declared twice", operator)
		}
		declared[operator] = true
	}
	detected := detectOperators(template.Query)
	for operator := range detected {
		if !declared[operator] {
			return fmt.Errorf("query uses %s but the template does not declare it", operator)
		}
	}
	for operator := range declared {
		if !detected[operator] {
			return fmt.Errorf("template declares %s but the query does not use it", operator)
		}
	}
	return nil
}

// isKnownOperator 判断一个算子是不是本项目认得的写法。
func isKnownOperator(operator Operator) bool {
	if operator == OperatorPhrase {
		return true
	}
	for _, known := range operatorTokens {
		if known == operator {
			return true
		}
	}
	return false
}
