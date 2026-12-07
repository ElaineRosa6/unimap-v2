package runtime

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/browser"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/github"
	"github.com/ElaineRosa6/unimap-v2/internal/health"
	"github.com/ElaineRosa6/unimap-v2/internal/hostinfo"
	"github.com/ElaineRosa6/unimap-v2/internal/icp"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
)

// SelfCheckInputs 汇总自检需要的运行时对象。所有字段都允许缺省：自检的前提是它
// 自己不能因为配置不全而失败——缺什么就报什么。
type SelfCheckInputs struct {
	ConfigPath  string
	Config      *config.Config
	ConfigError error
	Registry    *engine.EngineRegistry
	Skills      []string
	ICP         *icp.Client
	Fengniao    *fengniao.Client
	GitHub      *github.Client
	Capturer    *browser.Capturer
	PDTools     *pdtools.Manager
	Recon       *recon.Service
}

// selfCheckIntegrationOrder 是自检报告的固定集成顺序：进引擎注册表的引擎
// （registeredEngineNames 是装配顺序的唯一来源）之后是 GitHub 这条搜索通道。
// 顺序固定，CLI 报告与 MCP 返回值的行序每次都一样。
var selfCheckIntegrationOrder = append(append([]string(nil), registeredEngineNames...), "github")

// BuildSelfCheckSnapshot 从当前装配取一份本地事实快照。它不发任何网络请求：
// 上游可用性只能由真实查询证明（internal/health 的既有约定）。
//
// ctx 只用来读宿主信息（MCP initialize 带下来的那份）：不在会话里时宿主层整层
// 标 unverified，而不是猜一个默认值。
func BuildSelfCheckSnapshot(ctx context.Context, in SelfCheckInputs) selfcheck.Snapshot {
	if in.Config == nil && in.ConfigError == nil {
		in.ConfigError = errors.New("没有拿到配置对象")
	}
	snapshot := selfcheck.Snapshot{
		Now:         time.Now(),
		Host:        hostinfo.From(ctx),
		ConfigPath:  in.ConfigPath,
		ConfigError: in.ConfigError,
		Skills:      append([]string(nil), in.Skills...),
		Browser:     browserFacts(in),
		PDTools:     pdtoolsFacts(in.PDTools),
		Endpoints:   endpointFacts(in.Config),
		Optional:    optionalFacts(in),
		Recon:       reconFacts(in.Recon),
	}
	snapshot.Integrations, snapshot.Credentials = integrationFacts(in)
	return snapshot
}

// reconFacts 把实体扩展服务的装配事实翻成自检用的形状。nil 服务表示工作流没装
// （配置里 recon.enabled 是 false），这时报"没启用"，不编一份通道清单。
func reconFacts(service *recon.Service) selfcheck.Recon {
	if service == nil {
		return selfcheck.Recon{}
	}
	capabilities := service.Capabilities()
	facts := selfcheck.Recon{
		Enabled:   true,
		ICP:       capabilities.ICP,
		DNS:       capabilities.DNS,
		Subfinder: capabilities.Subfinder,
		DNSX:      capabilities.DNSX,
		Company:   capabilities.Company,
		Engines:   append([]string(nil), capabilities.EngineNames...),
	}
	for _, source := range capabilities.External {
		state := health.StateDisabled
		detail := "配置里关着：只有配置打开、并且调用方在一次运行里显式选择，才会被调用"
		if source.Enabled {
			state = health.StateReady
			detail = "配置里开着；实际是否调用还要调用方在一次运行里显式选择"
		}
		facts.External = append(facts.External, selfcheck.NamedComponent{
			Name:      source.Name,
			Component: health.Component{State: state, Detail: detail},
		})
	}
	return facts
}

func browserFacts(in SelfCheckInputs) selfcheck.Browser {
	enabled := in.Config != nil && in.Config.Browser.Enabled
	if in.Capturer == nil {
		return selfcheck.Browser{Enabled: enabled, Reason: "浏览器抓取器没有装配"}
	}
	status := in.Capturer.Status()
	return selfcheck.Browser{
		Enabled:    enabled,
		Available:  status.Available,
		ChromePath: status.ChromePath,
		ProfileDir: status.ProfileDir,
		Reason:     status.Reason,
	}
}

func pdtoolsFacts(manager *pdtools.Manager) health.Component {
	if manager == nil {
		return health.Component{State: health.StateDisabled, Detail: "PDTools 管理器没有装配"}
	}
	return manager.Status()
}

// integrationFacts 把配置与注册表对齐：配置里有谁、装了谁、装的那个带不带凭据。
// 三者不一致时如实报出来，而不是只报注册表里那几台。
func integrationFacts(in SelfCheckInputs) ([]selfcheck.Integration, []selfcheck.Credential) {
	records := ConfiguredCredentialRecords(in.Config)
	registered := make(map[string]engine.EngineAdapter)
	if in.Registry != nil {
		for _, name := range in.Registry.ListAdapters() {
			if adapter, err := in.Registry.GetAdapter(name); err == nil && adapter != nil {
				registered[name] = adapter
			}
		}
	}

	integrations := make([]selfcheck.Integration, 0, len(selfCheckIntegrationOrder))
	credentials := make([]selfcheck.Credential, 0)
	for _, name := range selfCheckIntegrationOrder {
		integration := selfcheck.Integration{
			Name:            name,
			Enabled:         EngineEnabled(in.Config, name),
			CredentialSlots: len(records[name]),
		}
		switch {
		case name == "github":
			// GitHub 是搜索 API，不是空间引擎：注册表里那些适配器回答的是资产
			// 结果集，所以它不进注册表，装的是搜索客户端与两个专用工具。"已注册"
			// 在这里的含义就是"有可调用的通道"，不要求必须有凭据——四条通道匿名
			// 可用。
			integration.Registered = in.GitHub != nil
			integration.Authenticated = in.GitHub != nil && in.GitHub.HasCredentials()
		case registered[name] != nil:
			adapter := registered[name]
			integration.Registered = true
			integration.Authenticated = adapter.IsAuthenticated()
		}
		integrations = append(integrations, integration)
		if name == "github" {
			// 与风鸟同理：不在引擎注册表里，凭据状态由客户端自己记着。
			credentials = append(credentials, gitHubCredentialFacts(in.GitHub)...)
			continue
		}
		credentials = append(credentials, credentialFacts(name, registered[name])...)
	}

	// 风鸟不返回资产结果集，因此不在引擎注册表里，但凭据是同一套池子：它的槽位
	// 状态同样要报出来，否则"哪把 Key 在冷却"在这里就断了。
	if in.Fengniao != nil {
		for _, state := range in.Fengniao.CredentialStates() {
			credentials = append(credentials, selfcheck.Credential{
				Integration: "fengniao",
				ID:          state.ID,
				Usable:      state.Usable,
				Kind:        state.Kind,
				Reason:      state.Reason,
				RetryAfter:  state.RetryAfter,
			})
		}
	}
	return integrations, credentials
}

// credentialFacts 只对注册表里的池子报槽位：没装配的集成没有运行时状态，编不出
// "冷却中/耗尽"这种结论——那时缺的是接入，不是凭据。
func credentialFacts(name string, adapter engine.EngineAdapter) []selfcheck.Credential {
	pooled, ok := adapter.(*pool.Pool)
	if !ok {
		return nil
	}
	states := pooled.CredentialStates()
	credentials := make([]selfcheck.Credential, 0, len(states))
	for _, state := range states {
		credentials = append(credentials, selfcheck.Credential{
			Integration: name,
			ID:          state.ID,
			Usable:      state.Usable,
			Kind:        state.Kind,
			Reason:      state.Reason,
			RetryAfter:  state.RetryAfter,
		})
	}
	return credentials
}

// gitHubCredentialFacts 报 GitHub 槽位的运行时状态。GitHub 和风鸟一样不在引擎
// 注册表里（它回答的是代码/提交线索，不是资产结果集），状态由搜索客户端自己记着，
// 所以这里直接从客户端取。
func gitHubCredentialFacts(client *github.Client) []selfcheck.Credential {
	if client == nil {
		return nil
	}
	states := client.CredentialStates()
	credentials := make([]selfcheck.Credential, 0, len(states))
	for _, state := range states {
		credentials = append(credentials, selfcheck.Credential{
			Integration: "github",
			ID:          state.ID,
			Usable:      state.Usable,
			Kind:        state.Kind,
			Reason:      state.Reason,
			RetryAfter:  state.RetryAfter,
		})
	}
	return credentials
}

// endpointFacts 只在本地检查地址写法：留空表示用适配器内置默认地址，写坏了的
// 地址是明确的错误。这里不发任何请求。
func endpointFacts(cfg *config.Config) []selfcheck.Endpoint {
	baseURLs := ConfiguredBaseURLs(cfg)
	endpoints := make([]selfcheck.Endpoint, 0, len(selfCheckIntegrationOrder))
	for _, name := range selfCheckIntegrationOrder {
		raw := strings.TrimSpace(baseURLs[name])
		endpoint := selfcheck.Endpoint{Integration: name, URL: raw, Valid: true, Note: "留空：使用适配器内置的默认地址"}
		if raw != "" {
			parsed, err := url.Parse(raw)
			switch {
			case err != nil:
				endpoint.Valid = false
				endpoint.Note = "不是合法的 URL：" + err.Error()
			case parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https"):
				endpoint.Valid = false
				endpoint.Note = "不是 http/https 地址（需要带主机名与 http(s) 协议头）"
			default:
				endpoint.Note = "地址语法在本地检查通过"
			}
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints
}

func optionalFacts(in SelfCheckInputs) []selfcheck.NamedComponent {
	components := make([]selfcheck.NamedComponent, 0, 2)
	if in.ICP != nil {
		components = append(components, selfcheck.NamedComponent{Name: "icp", Component: in.ICP.Status()})
	}
	if in.Fengniao != nil {
		components = append(components, selfcheck.NamedComponent{Name: "fengniao", Component: in.Fengniao.Status()})
	}
	return components
}
