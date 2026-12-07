// Package selfcheck 回答一个问题：当前这个进程能做什么、缺什么、怎么补。
//
// 它只消费一份本地事实快照（Snapshot）：不碰网络、不改配置、不做自动修复。
// 状态词全部复用 internal/health——"本地就绪但没跑过真实请求"（unverified）与
// "确实缺东西"（missing_dependency / error）是两个结论，自检不允许把它们混成
// 一句"通过"，也不允许把没验证过的能力写成 ready。
//
// 两个出口共用这一份实现：CLI 的 `unimap-cli doctor`（RenderText + 退出码）与
// MCP 技能 self_check（Report 直接序列化成结构化返回值）。
package selfcheck

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/hostinfo"
)

// Layer 是自检的层：宿主提供什么、本服务装了什么、上游能不能到（只做本地判定）。
type Layer string

const (
	// LayerHost 是宿主层：调用方手里有什么，只能由 MCP initialize 告诉我们。
	LayerHost Layer = "host"
	// LayerService 是服务层：本进程的装配与配置。
	LayerService Layer = "service"
	// LayerUpstream 是上游层：只做本地能判定的部分，不主动打上游。
	LayerUpstream Layer = "upstream"
)

// 条目名是稳定标识：调用方（包括 agent）用它引用一条结论，所以改名等于破坏契约。
const (
	ItemHostSession        = "host.mcp_session"
	ItemHostToolVisibility = "host.tool_visibility"
	ItemHostToolApproval   = "host.tool_approval"
	ItemHostSearch         = "host.search"
	ItemHostBrowser        = "host.browser"
	ItemHostFilesystem     = "host.filesystem"

	ItemServiceConfig      = "service.config"
	ItemServiceEngines     = "service.engines"
	ItemServiceCredentials = "service.credentials"
	ItemServiceSkills      = "service.skills"
	ItemServiceBrowser     = "service.browser"
	ItemServicePDTools     = "service.pdtools"
	ItemServiceRecon       = "service.recon"

	ItemUpstreamEndpoints = "upstream.endpoints"
)

// Item 是自检的一条结论。
type Item struct {
	Name  string `json:"name"`
	Layer Layer  `json:"layer"`
	// Component 复用 internal/health 的组件形状：状态、说明、可选的细分项。
	health.Component
	// Fix 是"缺什么要怎么补"。缺项一定有；service / upstream 两层里 ready 与
	// unverified 没有要补的，为空。宿主层是例外：那几条即使不是缺项也给出宿主侧的
	// 排查动作（例如工具没进快照、调用被审批拦），因为服务端看不到它们，只能递话。
	Fix string `json:"fix,omitempty"`
}

// Report 是一次自检的完整结果：它同时是 MCP 技能的返回值与 CLI 报告的来源。
type Report struct {
	CheckedAt time.Time `json:"checked_at"`
	// Ready 为 true 表示没有缺项。缺项 = 状态是 missing_dependency 或 error 的
	// 条目；unverified（本地就绪但没跑过真实请求）、partial（部分可用，例如某把
	// 凭据正在冷却）、disabled（明确关闭）都不是"该有却没有"。
	Ready bool `json:"ready"`
	// Summary 是固定第一条提示："我现在能做什么"，逐条列出可用集成、技能与缺项。
	Summary []string `json:"summary"`
	Items   []Item   `json:"items"`
	// NotReady 是缺项的条目名，与 Items 里的状态一一对应，方便调用方直接判断。
	NotReady []string `json:"not_ready,omitempty"`
}

// Integration 是一个对外查询集成在本进程里的装配事实。
type Integration struct {
	Name string
	// Enabled 是配置里的开关。
	Enabled bool
	// CredentialSlots 是配置里可用的凭据槽位数（空槽位在解析时已被丢弃）。
	CredentialSlots int
	// Registered 表示它现在装在引擎注册表里；Authenticated 表示那个适配器至少
	// 带着一把凭据。二者不同：注册了但没有凭据的适配器不会发出请求。
	Registered    bool
	Authenticated bool
}

// Credential 是一把凭据槽位的本地状态。它是进程内记忆，来自凭据池，不发请求。
type Credential struct {
	Integration string
	ID          string
	Usable      bool
	Kind        engine.CredentialFailureKind
	Reason      string
	RetryAfter  time.Time
}

// Endpoint 是一个集成的上游地址在本地检查的结果。
type Endpoint struct {
	Integration string
	URL         string
	Valid       bool
	// Note 说明这个地址是留空（用内置默认）还是为什么不合法。
	Note string
}

// Browser 是浏览器抓取能力的本地事实。
type Browser struct {
	Enabled bool
	// Available 表示浏览器可执行文件与 profile 目录都在本地存在——登录态是否
	// 还有效，只有真实抓取能证明。
	Available  bool
	ChromePath string
	ProfileDir string
	// Reason 在不可用时说明原因。
	Reason string
}

// NamedComponent 让可选上游在报告里保持固定顺序。
type NamedComponent struct {
	Name      string
	Component health.Component
}

// Recon 是实体扩展工作流（expand_entity）的本地装配事实。它只说明"接着哪些种子
// 扩充通道"，不代表任何通道被真实调用过——通道可用与否只有一次真实运行能证明。
type Recon struct {
	// Enabled 是工作流本身是否存在（配置开关打开并装配成功）。它为 false 时工具
	// 不会注册；为 true 也不代表有任何可用通道。
	Enabled bool
	// ICP 与 DNS 是两条种子扩充通道的本地可用性。
	ICP bool
	DNS bool
	// Subfinder 与 DNSX 是 DNS 阶段两个本地工具的可用性。DNS 单独表示系统
	// 解析器；三者互相独立。
	Subfinder bool
	DNSX      bool
	// Company 是企业数据通道（风鸟）是否接给实体扩展：接上才可能把品牌简称解析成
	// 完整企业名、才可能做股权穿透。
	Company bool
	// Engines 是本部署启用且有域名查询模板的引擎名（按固定顺序）。
	Engines []string
	// External 是装配着的外部来源，按名字与开关报出（默认关闭的也在列表里）。
	External []NamedComponent
}

// Snapshot 是一次自检的全部输入事实。所有字段都必须由调用方在本地取好：
// 配置、进程内装配、本地文件检查，没有任何网络调用。
type Snapshot struct {
	// Now 是自检时刻；零值由 Collect 补上 time.Now()。
	Now  time.Time
	Host hostinfo.Info

	ConfigPath  string
	ConfigError error

	// Integrations 是配置里能配凭据的集成，按固定顺序。
	Integrations []Integration
	// Credentials 是当前有运行时状态的凭据槽位（来自凭据池）。
	Credentials []Credential
	// Skills 是当前注册的技能名。
	Skills []string

	// Recon 是实体扩展工作流的装配事实。
	Recon Recon

	Browser  Browser
	PDTools  health.Component
	Optional []NamedComponent
	// Endpoints 是各集成的上游地址本地检查结果。
	Endpoints []Endpoint
}

// Collect 把一份本地事实快照判定成自检报告。它是纯函数：不做 I/O、不碰网络、
// 不改配置，同样的快照永远得到同样的报告。
func Collect(snapshot Snapshot) Report {
	report := Report{CheckedAt: snapshot.Now}
	if report.CheckedAt.IsZero() {
		report.CheckedAt = time.Now()
	}

	report.Items = append(report.Items, hostItems(snapshot.Host)...)
	report.Items = append(report.Items, serviceItems(snapshot)...)
	report.Items = append(report.Items, upstreamItems(snapshot)...)

	for _, item := range report.Items {
		switch item.State {
		case health.StateMissingDependency, health.StateError:
			report.NotReady = append(report.NotReady, item.Name)
		}
	}
	report.Ready = len(report.NotReady) == 0
	report.Summary = summary(snapshot, report)
	return report
}

// newItem 是唯一构造 Item 的地方：它把空状态（组件没装配时的零值）收成 disabled，
// 未知词不许进报告。
func newItem(name string, layer Layer, component health.Component, fix string) Item {
	if component.State == "" {
		component.State = health.StateDisabled
		if component.Detail == "" {
			component.Detail = "没有装配：这次自检没有拿到这个组件"
		}
	}
	return Item{Name: name, Layer: layer, Component: component, Fix: fix}
}

// ---------------------------------------------------------------- 宿主层

func hostItems(host hostinfo.Info) []Item {
	return []Item{
		hostSessionItem(host),
		hostToolVisibilityItem(host),
		hostToolApprovalItem(),
		hostSearchItem(),
		hostBrowserItem(),
		hostFilesystemItem(),
	}
}

func hostSessionItem(host hostinfo.Info) Item {
	if !host.Session {
		return newItem(ItemHostSession, LayerHost, health.Component{
			State:  health.StateUnverified,
			Detail: "这次自检没有跑在 MCP 会话里：clientInfo 与客户端能力由宿主在 initialize 时提供，本进程看不到",
		}, "在 MCP 客户端里调用 self_check 才能看到这一层；CLI 直接跑 doctor 时它永远是 unverified，这不是缺陷")
	}

	detail := "MCP initialize 完成"
	if described := host.Describe(); described != "" {
		detail += "，client=" + described
	} else {
		detail += "，但客户端没有报 clientInfo（协议允许不报）"
	}
	if host.ProtocolVersion != "" {
		detail += "，协议版本 " + host.ProtocolVersion
	}
	if capabilities := hostCapabilities(host); len(capabilities) > 0 {
		detail += "，声明能力 " + strings.Join(capabilities, ", ")
	} else {
		detail += "，没有声明任何客户端能力"
	}
	return newItem(ItemHostSession, LayerHost, health.Component{State: health.StateReady, Detail: detail}, "")
}

// hostCapabilities 只列出客户端确实声明过的能力：没声明的能力不出现在这里，
// 因为"没声明"和"不支持"是两件事。
func hostCapabilities(host hostinfo.Info) []string {
	capabilities := make([]string, 0, 6)
	if host.Roots {
		capabilities = append(capabilities, "roots")
	}
	if host.Sampling {
		capabilities = append(capabilities, "sampling")
	}
	if host.Elicitation {
		capabilities = append(capabilities, "elicitation")
	}
	for _, name := range host.Experimental {
		capabilities = append(capabilities, "experimental:"+name)
	}
	for _, name := range host.Extensions {
		capabilities = append(capabilities, "extension:"+name)
	}
	return capabilities
}

// hostToolVisibilityFix 是"连上了但没工具"这条实测坑的补救动作。
const hostToolVisibilityFix = "如果 mcp list 显示 enabled 但模型看不到工具：Codex 在 mcp_optional_startup_grace_ms 到期时就固定工具快照，之后才握手完的 server 仍然连着、也在列表里，但工具不进模型——把宽限期调大（本机实测 20000ms 后 13 个 server 全进）再重启会话。这是「连上了但没工具」，与「工具不存在」是两回事"

// hostToolVisibilityItem 回答"注册了"与"当前会话真能调用"的区别。服务端只能证明
// 自己：本工具现在正在被执行，说明它进了这次会话的工具快照。
func hostToolVisibilityItem(host hostinfo.Info) Item {
	if !host.Session {
		return newItem(ItemHostToolVisibility, LayerHost, health.Component{
			State:  health.StateUnverified,
			Detail: "CLI 进程没有 MCP 会话，工具快照无从谈起；服务端也看不到客户端最终暴露给模型的工具列表",
		}, hostToolVisibilityFix)
	}
	return newItem(ItemHostToolVisibility, LayerHost, health.Component{
		State:  health.StateReady,
		Detail: "self_check 现在正被调用，说明它进了当前会话的工具快照；其余工具有没有进快照，服务端无法观察（注册在服务端，可见性在客户端）",
	}, hostToolVisibilityFix)
}

// hostToolApprovalFix 是"工具在但被审批拦"这条实测坑的补救动作：与"工具不存在"
// 完全不同，所以两条提示必须分开。
const hostToolApprovalFix = "如果调用返回 `MCP tool call requires approval, but approval policy is never`：非交互运行的审批策略是 never，未声明免审批的工具会被拦下——给只读 server 配 default_tools_approval_mode = \"approve\"（写 \"auto\" 实测仍被拦）后重启会话。这与「工具根本不存在」的补救动作不同"

func hostToolApprovalItem() Item {
	return newItem(ItemHostToolApproval, LayerHost, health.Component{
		State:  health.StateUnverified,
		Detail: "审批拦截发生在客户端：被拦下来的调用根本到不了服务端，所以本服务观察不到；这次能执行只证明 self_check 自己没被拦",
	}, hostToolApprovalFix)
}

func hostSearchItem() Item {
	return newItem(ItemHostSearch, LayerHost, health.Component{
		State:  health.StateUnverified,
		Detail: "MCP 协议里没有「宿主有没有网页搜索」这个字段，服务端也不代发搜索请求（不抓 Google、不买 SERP）：搜索能力只能由调用方自己确认",
	}, "确认宿主侧有搜索能力（Codex 自带的 web search，或挂一个搜索类 MCP）；需要网页 dork 时由调用方自己搜，本服务不代发、也不抓搜索引擎页面")
}

func hostBrowserItem() Item {
	return newItem(ItemHostBrowser, LayerHost, health.Component{
		State:  health.StateUnverified,
		Detail: "宿主能不能自己开浏览器、点页面，只有宿主知道；服务端能判定的只有本项目自己的浏览器抓取通道（见 " + ItemServiceBrowser + "）",
	}, "需要渲染后的 DOM 时用本项目的 fetch_company_page 或 `unimap-cli browser capture`；需要宿主直接操作页面时，在宿主侧挂浏览器类工具")
}

func hostFilesystemItem() Item {
	return newItem(ItemHostFilesystem, LayerHost, health.Component{
		State:  health.StateUnverified,
		Detail: "文件读写不是 MCP 标准能力，服务端看不到宿主的文件权限",
	}, "宿主的文件读写由宿主自己决定；本服务只读写自己的 configs/、data/ 与临时目录")
}

// ---------------------------------------------------------------- 服务层

func serviceItems(snapshot Snapshot) []Item {
	items := []Item{
		configItem(snapshot),
		enginesItem(snapshot),
		credentialsItem(snapshot),
		skillsItem(snapshot),
		browserItem(snapshot),
		pdtoolsItem(snapshot),
		reconItem(snapshot),
	}
	return append(items, optionalItems(snapshot.Optional)...)
}

func configItem(snapshot Snapshot) Item {
	if snapshot.ConfigError != nil {
		return newItem(ItemServiceConfig, LayerService, health.Component{
			State:  health.StateError,
			Detail: "配置加载失败：" + snapshot.ConfigError.Error(),
		}, "检查 configs/config.yaml 是否存在、YAML 是否合法（可以从 configs/config.example.yaml 复制一份），改完重新运行自检")
	}
	detail := "配置已加载"
	if snapshot.ConfigPath != "" {
		detail += "：" + snapshot.ConfigPath
	}
	return newItem(ItemServiceConfig, LayerService, health.Component{State: health.StateReady, Detail: detail}, "")
}

// integrationTool 把一台集成的装配事实翻成细分状态。"配了凭据但没启用"和
// "启用了但没凭据"都是缺项，但补救动作不同，所以说明里要点名是哪一种。
func integrationTool(in Integration) health.Tool {
	switch {
	case !in.Enabled && in.CredentialSlots > 0:
		return health.Tool{
			State:  health.StateMissingDependency,
			Detail: fmt.Sprintf("配置里有 %d 把凭据，但 %s.enabled 是 false：这些凭据现在不会发出任何请求", in.CredentialSlots, in.Name),
		}
	case in.Enabled && in.CredentialSlots == 0:
		return health.Tool{
			State:  health.StateMissingDependency,
			Detail: fmt.Sprintf("%s.enabled 是 true，但没有可用凭据：这台集成不会发出请求", in.Name),
		}
	case in.Enabled && !in.Registered:
		return health.Tool{
			State:  health.StateMissingDependency,
			Detail: fmt.Sprintf("%s 已启用且有 %d 把凭据，但当前装配没有把它接进任何可调用的通道（引擎注册表或专用工具）：这些凭据不会发出请求", in.Name, in.CredentialSlots),
		}
	case in.Registered && in.Authenticated:
		return health.Tool{
			State:  health.StateUnverified,
			Detail: fmt.Sprintf("已注册，带 %d 把凭据；上游有效性未验证（自检不发请求）", in.CredentialSlots),
		}
	case in.Registered:
		return health.Tool{
			State:  health.StateMissingDependency,
			Detail: "已注册，但适配器没有可用凭据",
		}
	default:
		return health.Tool{State: health.StateDisabled, Detail: "配置里没有启用，也没有凭据"}
	}
}

func enginesItem(snapshot Snapshot) Item {
	tools := make(map[string]health.Tool, len(snapshot.Integrations))
	connected := make([]string, 0, len(snapshot.Integrations))
	broken := make([]string, 0, len(snapshot.Integrations))
	for _, in := range snapshot.Integrations {
		tool := integrationTool(in)
		tools[in.Name] = tool
		switch tool.State {
		case health.StateReady, health.StateUnverified, health.StatePartial:
			connected = append(connected, in.Name)
		case health.StateDisabled:
		default:
			broken = append(broken, in.Name)
		}
	}

	component := health.Component{Tools: tools}
	switch {
	case len(connected) > 0 && len(broken) == 0:
		component.State = health.StateUnverified
		component.Detail = fmt.Sprintf("%d 个集成配置齐全：%s。这一层只看本地装配；自检不发请求，上游有效性仍未验证",
			len(connected), strings.Join(connected, ", "))
	case len(connected) > 0:
		component.State = health.StateMissingDependency
		component.Detail = fmt.Sprintf("%d 个集成可用（%s），%d 个配置不一致或没接入（%s，见细分项）",
			len(connected), strings.Join(connected, ", "), len(broken), strings.Join(broken, ", "))
	default:
		component.State = health.StateMissingDependency
		component.Detail = "没有任何集成能发出请求：配置里没有启用的集成，也没有可用凭据"
	}

	fix := ""
	switch {
	case component.State != health.StateMissingDependency:
	case len(broken) > 0:
		fix = "按细分项逐条处理 configs/config.yaml：要用的集成打开 enabled、补 api_key；不用的把凭据删掉或把 enabled 设为 false；标着「没有接进引擎注册表」的是装配缺口，改配置不解决"
	default:
		fix = "在 configs/config.yaml 里启用至少一台引擎并填凭据，参考 configs/config.example.yaml"
	}
	return newItem(ItemServiceEngines, LayerService, component, fix)
}

func credentialsItem(snapshot Snapshot) Item {
	tools := make(map[string]health.Tool, len(snapshot.Credentials))
	usable, blocked := 0, 0
	var earliest time.Time
	for _, slot := range snapshot.Credentials {
		if slot.Usable {
			usable++
			tools[credentialName(slot)] = health.Tool{State: health.StateReady, Detail: "可用（还没有用真实请求验证过）"}
			continue
		}
		blocked++
		if !slot.RetryAfter.IsZero() && (earliest.IsZero() || slot.RetryAfter.Before(earliest)) {
			earliest = slot.RetryAfter
		}
		tools[credentialName(slot)] = health.Tool{State: health.StateMissingDependency, Detail: credentialBlockDetail(slot)}
	}

	component := health.Component{Tools: tools}
	switch {
	case len(snapshot.Credentials) == 0:
		component.State = health.StateMissingDependency
		component.Detail = "一把凭据都没有：配置里没填，也没有别的来源"
	case usable == 0:
		component.State = health.StateMissingDependency
		component.Detail = fmt.Sprintf("%d 把凭据现在全都不可用（%s，见细分项）", blocked, retryHint(earliest))
	case blocked > 0:
		component.State = health.StatePartial
		component.Detail = fmt.Sprintf("%d/%d 把凭据可用，%d 把暂时不可用：集成仍然会发出请求，只是可用凭据变少（见细分项）",
			usable, usable+blocked, blocked)
	default:
		component.State = health.StateUnverified
		component.Detail = fmt.Sprintf("%d 把凭据在本地可用；上游是否接受它们未经验证（自检不发请求）", usable)
	}

	if offline := offlineCredentialCount(snapshot.Integrations); offline > 0 {
		component.Detail += fmt.Sprintf("；另有 %d 把凭据属于当前不参与查询的集成（未启用或未接入），它们没有运行时状态", offline)
	}

	fix := ""
	switch component.State {
	case health.StateMissingDependency:
		if len(snapshot.Credentials) == 0 {
			fix = "在 configs/config.yaml 里给要用的集成填凭据（api_key 或 credentials 列表）"
		} else {
			fix = "等到最早恢复时间之后再试，或补一把新凭据（configs/config.yaml）；同一账号的多把 Key 不增加上游额度，别只堆数量"
		}
	case health.StatePartial:
		fix = "等最早恢复时间（见细分项）之后会自动轮换到冷却中的那把；急着用就补一把不同账号的凭据"
	}
	return newItem(ItemServiceCredentials, LayerService, component, fix)
}

// credentialName 是槽位在报告里的名字：id 来自配置或池子生成，报告只引用它，
// 不复述凭据本身。
func credentialName(slot Credential) string {
	if slot.ID != "" {
		return slot.ID
	}
	return slot.Integration + "#?"
}

func credentialBlockDetail(slot Credential) string {
	detail := credentialLabel(slot.Kind)
	if !slot.RetryAfter.IsZero() {
		detail += "，到 " + slot.RetryAfter.Format(time.RFC3339) + " 再给机会"
	}
	if slot.Reason != "" {
		detail += "：" + slot.Reason
	}
	return detail
}

// credentialLabel 把凭据级失败分类翻成一句人话，括号里保留 engine 的原始分类名，
// 报告里的 kind 就是那个值。
func credentialLabel(kind engine.CredentialFailureKind) string {
	switch kind {
	case engine.FailureRateLimited:
		return "被上游限流（rate_limited）"
	case engine.FailureQuotaExhausted:
		return "额度耗尽（quota_exhausted）"
	case engine.FailureInvalidCredential:
		return "被上游拒绝（invalid_credential）"
	case engine.FailureForbidden:
		return "档位或权限不足（forbidden）"
	case engine.FailureUpstream:
		return "上游故障（upstream_error）"
	case engine.FailureNetwork:
		return "网络不通（network_error）"
	case "":
		return "不可用（没有分类）"
	default:
		return "不可用（" + string(kind) + "）"
	}
}

func retryHint(earliest time.Time) string {
	if earliest.IsZero() {
		return "冷却是本地记忆，冷却结束前不会重试"
	}
	return "最早 " + earliest.Format(time.RFC3339) + " 恢复"
}

// offlineCredentialCount 数出"配了凭据但当前不参与查询"的槽位数：未启用的集成，
// 以及已启用但还没接进注册表的集成（例如适配器还没接上的那些）。
func offlineCredentialCount(integrations []Integration) int {
	count := 0
	for _, in := range integrations {
		if !in.Registered && in.CredentialSlots > 0 {
			count += in.CredentialSlots
		}
	}
	return count
}

func skillsItem(snapshot Snapshot) Item {
	if len(snapshot.Skills) == 0 {
		return newItem(ItemServiceSkills, LayerService, health.Component{
			State:  health.StateMissingDependency,
			Detail: "技能注册表是空的：这次进程里没有任何工具可调用",
		}, "检查装配（runtime.BuildSkillRegistry 的调用点）——这是代码装配问题，不是配置问题")
	}
	return newItem(ItemServiceSkills, LayerService, health.Component{
		State:  health.StateReady,
		Detail: fmt.Sprintf("已注册 %d 个技能：%s。注册在服务端，当前会话能不能调用见 %s", len(snapshot.Skills), strings.Join(snapshot.Skills, ", "), ItemHostToolVisibility),
	}, "")
}

func browserItem(snapshot Snapshot) Item {
	browser := snapshot.Browser
	if !browser.Enabled {
		detail := browser.Reason
		if detail == "" {
			detail = "browser.enabled 是 false"
		}
		return newItem(ItemServiceBrowser, LayerService, health.Component{State: health.StateDisabled, Detail: detail},
			"需要抓渲染后的 DOM（爱企查这类）时：把 browser.enabled 设为 true，并把 browser.profile_dir 指向一个已经登录过目标站点的 Chrome 用户数据目录")
	}
	if browser.Available {
		detail := "抓取器本地就绪"
		if browser.ChromePath != "" {
			detail += "：chrome=" + browser.ChromePath
		}
		if browser.ProfileDir != "" {
			detail += "，profile=" + browser.ProfileDir
		}
		detail += "。profile 里的登录态是否还有效，只有真实抓取能证明"
		return newItem(ItemServiceBrowser, LayerService, health.Component{State: health.StateUnverified, Detail: detail}, "")
	}

	detail := browser.Reason
	if detail == "" {
		detail = "browser.enabled 是 true，但抓取器不可用"
	}
	fix := "创建或修正 browser.profile_dir 指向的目录，并先用它启动一次浏览器登录目标站点（空 profile 等于发一次不带 Cookie 的请求）"
	if browser.ChromePath == "" {
		fix = "装 Chrome/Edge，或把 browser.chrome_path 指向浏览器可执行文件"
	}
	return newItem(ItemServiceBrowser, LayerService, health.Component{State: health.StateMissingDependency, Detail: detail}, fix)
}

func pdtoolsItem(snapshot Snapshot) Item {
	component := snapshot.PDTools
	// 逐工具状态才是"缺什么"：组件级 partial 说的是"还有别的工具能跑"，
	// 不代表缺的那些二进制不用补。
	if hasMissingTool(component) {
		return newItem(ItemServicePDTools, LayerService, health.Component{
			State:  health.StateMissingDependency,
			Detail: component.Detail,
			Tools:  component.Tools,
		}, "把缺的工具装进 PATH（或在 configs/config.yaml 的 pdtools 段写 pdtools.<tool>.binary_path）；不用的工具把 enabled 设为 false")
	}
	fix := ""
	switch component.State {
	case health.StateDisabled:
		fix = "本能力当前关闭：需要子域枚举、端口扫描、存活探测或漏洞模板时，在 configs/config.yaml 的 pdtools 段启用对应工具"
	case health.StateError:
		fix = "检查 configs/config.yaml 的 pdtools 段与二进制路径"
	}
	return newItem(ItemServicePDTools, LayerService, component, fix)
}

func hasMissingTool(component health.Component) bool {
	for _, tool := range component.Tools {
		if tool.State == health.StateMissingDependency || tool.State == health.StateError {
			return true
		}
	}
	return false
}

func optionalItems(components []NamedComponent) []Item {
	items := make([]Item, 0, len(components))
	for _, component := range components {
		items = append(items, newItem("service."+component.Name, LayerService, component.Component, optionalFix(component.Name, component.Component.State)))
	}
	return items
}

// optionalFixes 是可选上游"缺什么怎么补"的落点：指向具体的配置段。
var optionalFixes = map[string]string{
	"icp":      "需要 ICP 备案查询时：在 configs/config.yaml 的 icp 段把 enabled 设为 true，并把 base_url 填成 http/https 地址",
	"fengniao": "需要企业工商与风险查询时：在 configs/config.yaml 的 fengniao 段填 api_key，并把 enabled 设为 true",
}

func optionalFix(name string, state health.State) string {
	switch state {
	case health.StateDisabled, health.StateMissingDependency, health.StateError:
		if fix, ok := optionalFixes[name]; ok {
			return fix
		}
		return "检查 configs/config.yaml 里 " + name + " 段的 enabled、地址与凭据"
	default:
		return ""
	}
}

// reconFix 是实体扩展缺通道时唯一的补救落点：四条通道任选其一，工作流才扩得出
// 新种子。
const reconFix = "至少接一条种子扩充通道：把 configs/config.yaml 的 icp.enabled 设为 true；或把 recon.dns_enabled 设为 true（只用系统 DNS 也有效，还可再配置 pdtools.subfinder 与 pdtools.dnsx 扩充子域覆盖）；或把 recon.equity_enabled 与 fengniao.enabled 一起设为 true；或启用至少一台带域名查询模板的空间引擎"

// reconItem 报实体扩展工作流的装配事实：开没开、接了几条种子扩充通道、外部来源
// 是不是开着。它不发请求，所以通道一律只到"本地就绪"；一条通道都没有才是缺项。
func reconItem(snapshot Snapshot) Item {
	facts := snapshot.Recon
	if !facts.Enabled {
		return newItem(ItemServiceRecon, LayerService, health.Component{
			State:  health.StateDisabled,
			Detail: "配置里 recon.enabled 是 false（或服务没有装配）：实体扩展工具没有注册",
		}, reconFix)
	}

	tools := make(map[string]health.Tool, 6+len(facts.External))
	tools["icp"] = reconChannelTool(facts.ICP, "ICP 备案查询通道", "configs/config.yaml 的 icp.enabled 与 base_url")
	tools["dns"] = reconChannelTool(facts.DNS, "DNS 解析通道", "configs/config.yaml 的 recon.dns_enabled")
	tools["subfinder"] = reconChannelTool(facts.Subfinder, "子域枚举工具", "configs/config.yaml 的 pdtools.subfinder.enabled 与 binary_path")
	tools["dnsx"] = reconChannelTool(facts.DNSX, "批量 DNS 解析工具", "configs/config.yaml 的 pdtools.dnsx.enabled 与 binary_path")
	tools["company"] = reconChannelTool(facts.Company, "企业数据通道（品牌简称解析与股权穿透）", "configs/config.yaml 的 recon.equity_enabled 与 fengniao.enabled")
	if len(facts.Engines) == 0 {
		tools["engines"] = health.Tool{
			State:  health.StateDisabled,
			Detail: "本部署没有启用带域名查询模板的空间引擎",
		}
	} else {
		tools["engines"] = health.Tool{
			State:  health.StateReady,
			Detail: fmt.Sprintf("本部署启用 %d 台：%s", len(facts.Engines), strings.Join(facts.Engines, ", ")),
		}
	}
	for _, source := range facts.External {
		tools["external:"+source.Name] = health.Tool{
			State:  componentState(source.Component.State),
			Detail: source.Component.Detail,
		}
	}

	channels := make([]string, 0, 6)
	if facts.ICP {
		channels = append(channels, "ICP")
	}
	if facts.DNS {
		channels = append(channels, "DNS")
	}
	if facts.Subfinder {
		channels = append(channels, "subfinder")
	}
	if facts.DNSX {
		channels = append(channels, "dnsx")
	}
	if facts.Company {
		channels = append(channels, "企业数据")
	}
	if len(facts.Engines) > 0 {
		channels = append(channels, fmt.Sprintf("空间引擎 %d 台", len(facts.Engines)))
	}

	component := health.Component{Tools: tools}
	if len(channels) == 0 {
		component.State = health.StateMissingDependency
		component.Detail = "实体扩展已启用，但没有接上任何种子扩充通道（ICP / DNS / subfinder / dnsx / 企业数据 / 空间引擎都是关的）：只能做输入规范化与关联推断，扩不出新种子"
		return newItem(ItemServiceRecon, LayerService, component, reconFix)
	}
	component.State = health.StateUnverified
	component.Detail = fmt.Sprintf("实体扩展已启用，已接通道：%s。自检不发请求，通道是否真的可用只能由一次真实运行证明",
		strings.Join(channels, "、"))
	return newItem(ItemServiceRecon, LayerService, component, "")
}

// reconChannelTool 把一条通道的本地可用性翻成细分状态：没接上的通道说明该配哪个
// 字段，接上的通道也只能是"本地就绪"。
func reconChannelTool(available bool, label string, where string) health.Tool {
	if !available {
		return health.Tool{State: health.StateDisabled, Detail: label + "没有接上：" + where}
	}
	return health.Tool{State: health.StateReady, Detail: label + "已接上；是否真的可用只有真实查询能证明"}
}

// componentState 把空状态收成 disabled：细分项不允许出现空词。
func componentState(state health.State) health.State {
	if state == "" {
		return health.StateDisabled
	}
	return state
}

// ---------------------------------------------------------------- 上游层

func upstreamItems(snapshot Snapshot) []Item {
	tools := make(map[string]health.Tool, len(snapshot.Endpoints))
	invalid := 0
	for _, endpoint := range snapshot.Endpoints {
		if endpoint.Valid {
			tools[endpoint.Integration] = health.Tool{State: health.StateReady, Detail: endpointDetail(endpoint)}
			continue
		}
		invalid++
		tools[endpoint.Integration] = health.Tool{State: health.StateError, Detail: endpointDetail(endpoint)}
	}

	component := health.Component{Tools: tools}
	switch {
	case len(snapshot.Endpoints) == 0:
		component.State = health.StateUnverified
		component.Detail = "没有可检查的上游地址：这次自检没有拿到任何集成的地址配置"
	case invalid > 0:
		component.State = health.StateError
		component.Detail = fmt.Sprintf("%d/%d 个集成的上游地址在本地就不合法（见细分项）", invalid, len(snapshot.Endpoints))
	default:
		component.State = health.StateUnverified
		component.Detail = "上游地址语法在本地检查通过；凭据配没配见 " + ItemServiceCredentials + "。真实可用性只能由真实查询证明——自检不发请求，不烧额度"
	}

	fix := ""
	if invalid > 0 {
		fix = "把 configs/config.yaml 里对应集成的 base_url 改成 http/https 地址（留空表示用适配器内置的默认地址）"
	}
	return []Item{newItem(ItemUpstreamEndpoints, LayerUpstream, component, fix)}
}

func endpointDetail(endpoint Endpoint) string {
	if endpoint.URL == "" {
		return endpoint.Note
	}
	if endpoint.Note == "" {
		return endpoint.URL
	}
	return endpoint.URL + " — " + endpoint.Note
}

// ---------------------------------------------------------------- 首条提示

// summary 组装固定第一条提示："我现在能做什么"。只列当前真的能发请求的集成与已注册
// 的技能，并把缺项名字点出来——调用方读第一段就知道下一步该看哪几条。
func summary(snapshot Snapshot, report Report) []string {
	lines := make([]string, 0, 5)

	connected := make([]string, 0, len(snapshot.Integrations))
	pending := make([]string, 0, len(snapshot.Integrations))
	for _, in := range snapshot.Integrations {
		if in.Registered && in.Authenticated {
			connected = append(connected, in.Name)
			continue
		}
		if in.Enabled && in.CredentialSlots > 0 {
			pending = append(pending, in.Name)
		}
	}
	if len(connected) == 0 {
		lines = append(lines, "现在能发出请求的集成：无")
	} else {
		lines = append(lines, fmt.Sprintf("现在能发出请求的集成（%d）：%s。本地配置齐全，但自检没有发过真实请求，所以它们仍是 unverified，不代表上游一定可用",
			len(connected), strings.Join(connected, ", ")))
	}
	if len(pending) > 0 {
		lines = append(lines, fmt.Sprintf("配置了但当前不参与查询的集成（%d）：%s", len(pending), strings.Join(pending, ", ")))
	}
	if len(snapshot.Skills) == 0 {
		lines = append(lines, "已注册技能：无")
	} else {
		lines = append(lines, fmt.Sprintf("已注册技能（%d）：%s", len(snapshot.Skills), strings.Join(snapshot.Skills, ", ")))
	}
	for _, component := range snapshot.Optional {
		if component.Component.Usable() {
			lines = append(lines, fmt.Sprintf("可选数据源 %s：%s（%s）", component.Name, component.Component.State, component.Component.Detail))
		}
	}
	if len(report.NotReady) == 0 {
		lines = append(lines, "缺项：无")
	} else {
		lines = append(lines, fmt.Sprintf("缺项（%d）：%s —— 每条的「怎么补」见对应条目", len(report.NotReady), strings.Join(report.NotReady, ", ")))
	}
	return lines
}

// sortedToolNames 让报告里的细分项顺序稳定（JSON 对象不保序，渲染必须自己排）。
func sortedToolNames(tools map[string]health.Tool) []string {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
