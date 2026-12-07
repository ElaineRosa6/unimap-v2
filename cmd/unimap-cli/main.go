package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/aiqicha"
	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/browser"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
	"github.com/ElaineRosa6/unimap-v2/internal/engine/pool"
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	"github.com/ElaineRosa6/unimap-v2/internal/recon"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/selfcheck"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/skill"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "doctor":
			runDoctor(os.Args[2:])
			return
		case "version", "-version", "--version":
			fmt.Println("unimap-cli " + appversion.Full())
			return
		case "engines":
			runEngines(os.Args[2:])
			return
		case "tools":
			runTools(os.Args[2:])
			return
		case "quota":
			runQuota(os.Args[2:])
			return
		case "apikey":
			runAPIKey(os.Args[2:])
			return
		case "browser":
			runBrowser(os.Args[2:])
			return
		case "company":
			runCompany(os.Args[2:])
			return
		case "recon":
			runRecon(os.Args[2:])
			return
		case "call":
			// 通用动词：跑任意已注册技能。技能表只有一份（服务端注册表），
			// CLI 因此不必为每个工具再加一个子命令。
			runCall(os.Args[2:])
			return
		}
	}

	// Direct query mode
	query := flag.String("q", "", "Engine-native query (e.g. title=\"login\")")
	eng := flag.String("e", "fofa", "Comma-separated engines")
	limit := flag.Int("l", 50, "Result limit")
	format := flag.String("format", "table", "Output format: table or json")
	configPath := flag.String("c", "configs/config.yaml", "Config file path")
	timeout := flag.Int("timeout", 60, "Timeout in seconds")
	flag.Parse()

	if *query == "" {
		fmt.Fprintf(os.Stderr, "Usage: unimap-cli -q '<query>' [-e fofa,hunter] [-l 50] [--format json]\n")
		fmt.Fprintf(os.Stderr, "Subcommands: doctor, engines, tools, quota, apikey, browser, company, recon, call, version\n")
		os.Exit(1)
	}

	cfgManager := config.NewManager(*configPath)
	if err := cfgManager.Load(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	cfg := cfgManager.GetConfig()
	if cfg == nil {
		fmt.Fprintln(os.Stderr, "Error: config manager returned no configuration")
		os.Exit(1)
	}

	registry := buildRegistry(cfg)
	engines := strings.Split(*eng, ",")
	queries := make(map[string]string)
	for _, e := range engines {
		e = strings.TrimSpace(e)
		if e != "" {
			queries[e] = *query
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeout)*time.Second)
	defer cancel()

	resp, err := executeQuery(ctx, cfg, registry, queries, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// 把这次真实结局记进账本：`engines` 下次报的是"上游怎么回的"，
	// 而不是"配置里写没写"。
	recordEngineOutcomes(cfg, resp)

	if *format == "json" {
		_ = json.NewEncoder(os.Stdout).Encode(resp)
		return
	}

	fmt.Fprintf(os.Stderr, "Found %d results\n", resp.TotalCount)
	for e, c := range resp.EngineStats {
		fmt.Fprintf(os.Stderr, "  %s: %d\n", e, c)
	}
	for _, a := range resp.Assets {
		fmt.Printf("%s\t%d\t%s\t%s\t%s\n", a.IP, a.Port, a.Protocol, a.Title, a.Source)
	}
}

func runAPIKey(args []string) {
	fs := flag.NewFlagSet("apikey", flag.ExitOnError)
	store := fs.String("store", "./data/api_keys.json", "API key store path")
	description := fs.String("description", "CLI generated key", "key description")
	permissions := fs.String("permissions", "api:read,api:execute,api:write", "comma-separated permissions")
	expires := fs.Duration("expires", 365*24*time.Hour, "key lifetime; 0 means no expiration")
	_ = fs.Parse(args)
	manager := auth.NewAPIKeyManager(*store)
	defer manager.Stop()
	perms := make([]string, 0)
	for _, permission := range strings.Split(*permissions, ",") {
		if permission = strings.TrimSpace(permission); permission != "" {
			perms = append(perms, permission)
		}
	}
	key, err := manager.GenerateAPIKey(*description, perms, *expires)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if err := manager.SyncErr(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to persist API key: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(key.Key)
}

func executeQuery(ctx context.Context, cfg *config.Config, registry *engine.EngineRegistry, queries map[string]string, limit int) (*service.QueryResponse, error) {
	svc := service.NewV2QueryService(registry)
	skillruntime.ApplySystemOptions(cfg, svc)
	return svc.ExecuteNativeQuery(ctx, queries, limit)
}

func buildRegistry(cfg *config.Config) *engine.EngineRegistry {
	return skillruntime.BuildEngineRegistry(cfg)
}

func loadConfig(path string) (*config.Config, error) {
	cfgManager := config.NewManager(path)
	if err := cfgManager.Load(); err != nil {
		return nil, err
	}
	cfg := cfgManager.GetConfig()
	if cfg == nil {
		return nil, fmt.Errorf("config manager returned no configuration")
	}
	return cfg, nil
}

// runDoctor 是"我现在能做什么、缺什么、怎么补"的 CLI 出口：报告给人看，退出码给
// 脚本用（0 全就绪、1 有缺项）。
func runDoctor(args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	configPath := fs.String("c", "configs/config.yaml", "Config file path")
	_ = fs.Parse(args)
	report := doctorReport(*configPath)
	fmt.Print(selfcheck.RenderText(report))
	if !report.Ready {
		os.Exit(1)
	}
}

// doctorReport 装配一次自检并返回报告：不打印、不退出，方便测试直接断言结论。
func doctorReport(configPath string) selfcheck.Report {
	inputs := skillruntime.SelfCheckInputs{ConfigPath: configPath}
	cfg, err := loadConfig(configPath)
	if err != nil {
		// 配置加载失败正是自检要解释的情况之一，所以不在这里退出：报告里会有一条
		// service.config 的 error，并附上"怎么补"。
		inputs.ConfigError = err
	} else {
		inputs.Config = cfg
	}
	inputs.Registry = skillruntime.BuildEngineRegistry(cfg)
	inputs.ICP = skillruntime.BuildICPClient(cfg)
	inputs.Fengniao = skillruntime.BuildFengniaoClient(cfg)
	inputs.GitHub = skillruntime.BuildGitHubClient(cfg)
	inputs.Capturer = skillruntime.BuildBrowserCapturer(cfg)
	inputs.PDTools = skillruntime.BuildPDToolsManager(cfg)
	// 技能列表按服务端同一处装配取：CLI 报的是"这个部署有哪些工具"，所以列表必须
	// 与 MCP 服务注册的那一份一致（含 self_check 自己）。
	queryService := service.NewV2QueryService(inputs.Registry)
	skillruntime.ApplySystemOptions(cfg, queryService)
	reconService := skillruntime.BuildReconService(cfg, inputs.ICP, inputs.Fengniao, queryService, inputs.PDTools)
	inputs.Recon = reconService
	inputs.Skills = skillruntime.BuildSkillRegistry(
		queryService, inputs.Registry, inputs.ICP, inputs.Fengniao, inputs.GitHub, inputs.Capturer, &inputs,
		skillruntime.BuildEvidenceStore(cfg),
		reconService,
		skillruntime.BuildReachabilityProber(cfg),
	).List()
	// CLI 里没有 MCP 会话，宿主层因此如实标 unverified，而不是猜一个宿主能力。
	return selfcheck.Collect(skillruntime.BuildSelfCheckSnapshot(context.Background(), inputs))
}

func runEngines(args []string) {
	fs := flag.NewFlagSet("engines", flag.ExitOnError)
	configPath := fs.String("c", "configs/config.yaml", "Config file path")
	_ = fs.Parse(args)
	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	registry := buildRegistry(cfg)
	fmt.Printf("%-12s %-10s\n", "INTEGRATION", "CREDENTIAL SLOTS")
	for _, name := range registry.ListAdapters() {
		adapter, err := registry.GetAdapter(name)
		if err != nil {
			continue
		}
		printCredentialStates(name, credentialStates(adapter))
	}
	// 风鸟不返回资产结果集，因此不在引擎注册表里，但凭据池是同一套。
	if client := skillruntime.BuildFengniaoClient(cfg); client.IsEnabled() {
		printCredentialStates("fengniao", fengniaoCredentialStates(client))
	}
	// 凭据槽位只说明"配上了"，这一列才是"上游认不认"。
	printEngineHistory(cfg)
}

// credentialSlotState 是 CLI 需要的槽位状态：报告用的是本地记忆，不碰上游。
type credentialSlotState struct {
	ID         string
	Blocked    bool
	Kind       string
	Reason     string
	RetryAfter time.Time
}

// credentialStates 把适配器暴露的槽位状态转成 CLI 的通用形状。没有池的引擎
// （比如"配了但没凭据"的未认证适配器）返回空列表，而不是伪造一个槽位。
func credentialStates(adapter engine.EngineAdapter) []credentialSlotState {
	switch typed := adapter.(type) {
	case *pool.Pool:
		states := typed.CredentialStates()
		converted := make([]credentialSlotState, 0, len(states))
		for _, state := range states {
			converted = append(converted, credentialSlotState{
				ID:         state.ID,
				Blocked:    state.Blocked,
				Kind:       string(state.Kind),
				Reason:     state.Reason,
				RetryAfter: state.RetryAfter,
			})
		}
		return converted
	default:
		return nil
	}
}

// fengniaoCredentialStates 与 credentialStates 同形，只是风鸟客户端不实现引擎接口。
func fengniaoCredentialStates(client *fengniao.Client) []credentialSlotState {
	states := client.CredentialStates()
	converted := make([]credentialSlotState, 0, len(states))
	for _, state := range states {
		converted = append(converted, credentialSlotState{
			ID:         state.ID,
			Blocked:    state.Blocked,
			Kind:       string(state.Kind),
			Reason:     state.Reason,
			RetryAfter: state.RetryAfter,
		})
	}
	return converted
}

// printCredentialStates 打印一台集成下面的每个槽位：可用，还是冷却中、为什么、
// 什么时候再给机会。凭据池的切换矩阵因此不必靠一句"全部失败"去猜。
func printCredentialStates(name string, states []credentialSlotState) {
	fmt.Printf("%-12s %d\n", name, len(states))
	if len(states) == 0 {
		fmt.Printf("  %-24s %s\n", "-", "没有可用凭据（集成在配置里，但不会发出请求）")
		return
	}
	for _, state := range states {
		fmt.Printf("  %-24s %s\n", state.ID, credentialStateLine(state))
	}
}

func runTools(args []string) {
	fs := flag.NewFlagSet("tools", flag.ExitOnError)
	_ = fs.Parse(args)
	mgr := pdtools.NewManager(pdtools.ToolsConfig{
		Subfinder: pdtools.ToolConfig{Enabled: true, BinaryPath: "subfinder"},
		Naabu:     pdtools.ToolConfig{Enabled: true, BinaryPath: "naabu"},
		Httpx:     pdtools.ToolConfig{Enabled: true, BinaryPath: "httpx"},
		Nuclei:    pdtools.ToolConfig{Enabled: true, BinaryPath: "nuclei"},
		Dnsx:      pdtools.ToolConfig{Enabled: true, BinaryPath: "dnsx"},
	})
	report := mgr.CheckInstallation(context.Background())
	fmt.Printf("PDTools: %d/%d installed\n\n", report.InstalledCount, report.TotalCount)
	for _, t := range report.Tools {
		status := "✗"
		if t.Installed {
			status = "✓"
		}
		ver := t.Version
		if ver == "" {
			ver = "-"
		}
		fmt.Printf("  %s %-12s %-15s %s\n", status, t.Tool, ver, t.BinaryPath)
	}
}

func runQuota(args []string) {
	fs := flag.NewFlagSet("quota", flag.ExitOnError)
	configPath := fs.String("c", "configs/config.yaml", "Config file path")
	_ = fs.Parse(args)
	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	registry := buildRegistry(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	quotas := registry.GetQuotaStatus(ctx)
	fmt.Printf("%-12s %-10s %-15s\n", "ENGINE", "HAS_KEY", "BALANCE")
	for _, name := range registry.ListAdapters() {
		q, ok := quotas[name]
		if !ok || q == nil {
			continue
		}
		balance := fmt.Sprintf("%.0f", q.APIKeyBalance)
		if !q.HasAPIKey {
			balance = "-"
		} else if !q.BalanceKnown {
			balance = "unknown"
			if strings.TrimSpace(q.Error) != "" {
				balance = "unknown (" + strings.TrimSpace(q.Error) + ")"
			}
		}
		fmt.Printf("%-12s %-10v %-15s\n", name, q.HasAPIKey, balance)
		adapter, err := registry.GetAdapter(name)
		if err != nil {
			continue
		}
		for _, state := range credentialStates(adapter) {
			fmt.Printf("  %-24s %s\n", state.ID, credentialStateLine(state))
		}
	}
}

// credentialStateLine 把槽位状态压成一行：冷却中的槽位要说清原因和重试时间，
// 只说"不可用"等于把问题推给使用者去猜。
func credentialStateLine(state credentialSlotState) string {
	if !state.Blocked {
		return "usable"
	}
	line := fmt.Sprintf("cooling (%s) until %s", state.Kind, state.RetryAfter.Format(time.RFC3339))
	if state.Reason != "" {
		line += ": " + state.Reason
	}
	return line
}

// browserUsage 说明抓取入口怎么用，重点是"登录态在 Chrome profile 里"这件事：
// 用错目录去抓，结果只会是登录页，而不是数据。
func browserUsage() {
	fmt.Fprint(os.Stderr, `Usage: unimap-cli browser <status|capture>

  status                                    说明抓取能力是否可用（不启动浏览器）
  capture --url <url> [--out <file>]        抓取渲染完成后的 DOM

抓取用的是 browser.profile_dir 指向的那个 Chrome 用户数据目录里的登录态。
先用它启动一次浏览器并登录目标站点，再抓取：

  chrome.exe --user-data-dir="<profile_dir>"

配置里不写、也不会接收 cookie 或 Authorization：凭据始终只在浏览器手里。
`)
}

func runBrowser(args []string) {
	if len(args) == 0 {
		browserUsage()
		os.Exit(1)
	}

	switch args[0] {
	case "status":
		fs := flag.NewFlagSet("browser status", flag.ExitOnError)
		configPath := fs.String("c", "configs/config.yaml", "Config file path")
		_ = fs.Parse(args[1:])
		cfg, err := loadConfig(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		status := skillruntime.BuildBrowserCapturer(cfg).Status()
		fmt.Printf("available:   %v\n", status.Available)
		fmt.Printf("chrome_path: %s\n", status.ChromePath)
		fmt.Printf("profile_dir: %s\n", status.ProfileDir)
		if status.Reason != "" {
			fmt.Printf("reason:      %s\n", status.Reason)
		}
		if !status.Available {
			os.Exit(1)
		}
		return
	case "capture":
		fs := flag.NewFlagSet("browser capture", flag.ExitOnError)
		configPath := fs.String("c", "configs/config.yaml", "Config file path")
		target := fs.String("url", "", "http/https URL to capture")
		out := fs.String("out", "", "write the DOM to this file instead of stdout")
		timeout := fs.Int("timeout", 0, "override the configured timeout, in seconds")
		_ = fs.Parse(args[1:])

		if strings.TrimSpace(*target) == "" {
			fmt.Fprintln(os.Stderr, "Error: --url is required")
			os.Exit(1)
		}
		cfg, err := loadConfig(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if *timeout > 0 {
			cfg.Browser.Timeout = *timeout
		}
		capturer := skillruntime.BuildBrowserCapturer(cfg)

		// 配置里没写 timeout 时用抓取器自己的默认值，否则这里的上下文会立刻过期。
		timeoutBudget := time.Duration(cfg.Browser.Timeout) * time.Second
		if timeoutBudget <= 0 {
			timeoutBudget = browser.DefaultTimeout
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeoutBudget)
		defer cancel()
		page, err := capturer.Capture(ctx, *target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}

		if *out != "" {
			if err := os.WriteFile(*out, []byte(page.HTML), 0o600); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
		} else {
			fmt.Print(page.HTML)
		}
		fmt.Fprintf(os.Stderr, "captured %s: %d bytes in %dms (profile %s)\n", page.URL, page.Bytes, page.DurationMS, page.ProfileDir)
		if page.BudgetSkipped {
			fmt.Fprintln(os.Stderr, "budget skipped: 页面里有没结束的请求，这次直接取 load 之后的 DOM；服务端已渲染的内容仍然在里面")
		}
		return
	default:
		browserUsage()
		os.Exit(1)
	}
}

// companyUsage 说明企业查询入口。必须讲清两件事：关键词要中文（上游只索引中文名），
// 维度查询要先定主体——简称会命中多家，那时必须用 --entid 明确指定是哪一家。
// stringList 是"可以写多次"的字符串参数：--unit-name A --unit-name B。
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("empty value")
	}
	*l = append(*l, trimmed)
	return nil
}

func reconUsage() {
	fmt.Fprint(os.Stderr, `实体扩展工作流：从种子主体扩出关联域名与资产，每个阶段都带来源与时间。

  unimap-cli recon --unit-name <完整单位名> [--domain <根域名>] [--unit-name ...]
  unimap-cli recon --list <名单文件> [--list-format json|csv]
                   [--engines fofa,hunter] [--include-external-sources]
                   [-c 配置] [--format json|summary]

  种子至少给一个：
    --unit-name  已确认的完整单位名，走 ICP 备案枚举扩域名（可重复）
    --domain     已确认的根域名，直接进入扩展（可重复）
    --list       外部主体名单文件（JSON/CSV），优先于付费数据源
    --keyword    品牌简称：装上企业数据通道（recon.equity_enabled + fengniao.enabled）
                 时会先做一次模糊搜索，只有落成唯一（或与简称一字不差的）完整企业名
                 才变成可查的种子；没装通道、上游没有匹配、或命中多家时它仍然是
                 needs_resolution 并写明原因——那不是"没有备案"

  上限参数既可以调小也可以调大，但都夹在部署的配置值上：--max-subjects、
  --max-root-domains、--max-engine-searches、--max-assets、--max-http-requests、
  --deadline-seconds、--max-equity-companies、--recursion-rounds。配置里没写这一项时，
  内置默认值就是天花板，所以想跑得更大要先把配置值抬起来——单次请求越不过配置。

  翻页深度、扫描轮数与股权层数另有独立的部署硬上限，可以在配置值与硬上限之间往上调：
  --max-icp-pages（配置 icp_pages_hard_max，默认 200）、
  --icp-rounds（配置 icp_scan_rounds_max，默认 3）、
  --equity-rounds（配置 equity_rounds_max，默认 3）。多扫一轮的用处是：上游对同一个
  页码在不同时间返回不同的行，重扫一遍从第 1 页开始取并集，能补上第一轮没看到的记录。
  调深不等于调快——最小间隔、退避、HTTP 预算与运行期限都不变，被限流就不再开新轮。

  股权穿透（集团视图，配置 recon.equity_enabled，默认关）：拿完整企业名去企业数据
  通道定主体，再顺着对外投资（B4）与股东（B2）两个方向走配置的层数，把母公司与子公司
  加成新的种子，每条关系给层级与持股比例原值。层数可以往上调（--equity-rounds，最多到
  部署的 equity_rounds_max），接纳的公司数夹在配置值上（--max-equity-companies，种子
  也算在内）。名字不像企业形态的行（自然人股东很常见）只记关系、不当种子去查。

  回灌（配置 recon.max_recursion_rounds，默认 0 = 关）：把上一轮资产里新出现的根域名
  当成新种子再查一轮，--recursion-rounds 在配置值之内选。每轮只查新域名，不重查；各轮
  共用同一份引擎查询、HTTP 与资产预算，所以多轮是扩面，不是抬上限。产出有限：引擎报的
  主机名大多归回已经查过的根域，真正的新域名主要来自跨根的证书/org 命中。

  外部来源要两把开关同时打开才调用：命令行 --include-external-sources，且配置里
  recon.external_sources.<name>.enabled 是 true（默认关）。打开意味着把种子域名
  披露给第三方接口。

  上游限流导致的空结果记在 uncertain 里，不当成"确实没有"；关联推断带置信度，
  不是事实。运行记录追加到 <persistence.directory>/recon/runs.jsonl。
`)
}

func runRecon(args []string) {
	if len(args) == 0 {
		reconUsage()
		os.Exit(1)
	}

	fs := flag.NewFlagSet("recon", flag.ExitOnError)
	configPath := fs.String("c", "configs/config.yaml", "Config file path")
	var unitNames, rootDomains stringList
	fs.Var(&unitNames, "unit-name", "已确认的完整单位名，可重复")
	fs.Var(&rootDomains, "domain", "已确认的根域名，可重复")
	keyword := fs.String("keyword", "", "品牌简称：装了企业数据通道时先做一次模糊搜索定主体，定不下来就只有提示")
	listPath := fs.String("list", "", "外部主体名单文件（JSON 或 CSV）")
	listFormat := fs.String("list-format", "", "名单格式：json / csv；留空按内容判断")
	engines := fs.String("engines", "", "逗号分隔的引擎名；留空表示所有带域名模板的引擎")
	includeExternal := fs.Bool("include-external-sources", false, "允许调用 crt.sh 这类第三方来源（配置也要打开）")
	maxSubjects := fs.Int("max-subjects", 0, "本次运行的种子上限（可升可降，夹在配置值上；0 用配置值）")
	maxRootDomains := fs.Int("max-root-domains", 0, "根域名上限（可升可降，夹在配置值上；0 用配置值）")
	maxEngineSearches := fs.Int("max-engine-searches", 0, "引擎查询次数上限（可升可降，夹在配置值上；0 用配置值）")
	maxAssets := fs.Int("max-assets", 0, "资产上限（可升可降，夹在配置值上；0 用配置值）")
	maxHTTPRequests := fs.Int("max-http-requests", 0, "HTTP 请求上限（可升可降，夹在配置值上；0 用配置值）")
	maxICPPages := fs.Int("max-icp-pages", 0, "每轮 ICP 翻页深度（可上调到 icp_pages_hard_max；0 用配置值）")
	icpRounds := fs.Int("icp-rounds", 0, "ICP 备案列表扫描轮数（可上调到 icp_scan_rounds_max；0 用配置值）")
	equityRounds := fs.Int("equity-rounds", 0, "股权穿透层数（可上调到 equity_rounds_max；0 用配置值）")
	maxEquityCompanies := fs.Int("max-equity-companies", 0, "股权穿透接纳的公司数上限，种子也在内（可升可降，夹在配置值上；0 用配置值）")
	recursionRounds := fs.Int("recursion-rounds", 0, "回灌轮数：把上一轮新发现的根域名当新种子再查一轮（可升可降，夹在配置值上；0 用配置值）")
	deadlineSeconds := fs.Int("deadline-seconds", 0, "整次运行的期限秒数（可升可降，夹在配置值上；0 用配置值）")
	format := fs.String("format", "json", "Output format: json or summary")
	_ = fs.Parse(args)

	request := recon.Request{
		UnitNames:              unitNames,
		RootDomains:            rootDomains,
		Keyword:                strings.TrimSpace(*keyword),
		IncludeExternalSources: *includeExternal,
		MaxSubjects:            *maxSubjects,
		MaxRootDomains:         *maxRootDomains,
		MaxEngineSearches:      *maxEngineSearches,
		MaxAssets:              *maxAssets,
		MaxHTTPRequests:        *maxHTTPRequests,
		MaxICPPages:            *maxICPPages,
		ICPRounds:              *icpRounds,
		EquityRounds:           *equityRounds,
		MaxEquityCompanies:     *maxEquityCompanies,
		RecursionRounds:        *recursionRounds,
		DeadlineSeconds:        *deadlineSeconds,
	}
	for _, name := range strings.Split(*engines, ",") {
		if name = strings.TrimSpace(name); name != "" {
			request.Engines = append(request.Engines, name)
		}
	}
	if list := strings.TrimSpace(*listPath); list != "" {
		content, err := os.ReadFile(list)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		request.SubjectList = string(content)
		request.SubjectListFormat = *listFormat
	}
	if len(request.UnitNames) == 0 && len(request.RootDomains) == 0 &&
		request.SubjectList == "" && request.Keyword == "" {
		fmt.Fprintln(os.Stderr, "Error: 至少给一个种子：--unit-name / --domain / --list / --keyword")
		reconUsage()
		os.Exit(1)
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	queryService := service.NewV2QueryService(buildRegistry(cfg))
	skillruntime.ApplySystemOptions(cfg, queryService)
	reconService := skillruntime.BuildReconService(cfg, skillruntime.BuildICPClient(cfg), skillruntime.BuildFengniaoClient(cfg), queryService, skillruntime.BuildPDToolsManager(cfg))
	if reconService == nil {
		fmt.Fprintln(os.Stderr, "Error: recon 没有启用：把 configs/config.yaml 的 recon.enabled 设为 true")
		os.Exit(1)
	}
	capabilities := reconService.Capabilities()
	if !capabilities.ICP && !capabilities.DNS && !capabilities.Subfinder && !capabilities.DNSX && !capabilities.Company && capabilities.Engines == 0 {
		fmt.Fprintln(os.Stderr, "Warning: 没有任何种子扩充通道（ICP / DNS / subfinder / dnsx / 企业数据 / 空间引擎都没接）：这次运行只能做输入规范化，扩不出新种子")
	}

	result, err := reconService.Run(context.Background(), request)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if *format == "summary" {
		printReconSummary(result, reconService.Store().Path())
		return
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(encoded))
}

// printReconSummary 打一行结论，再逐阶段、逐关联、逐不确定项各打一行：给人看
// "这次跑到哪、拿到多少、哪里没拿到可靠答案"。
func printReconSummary(result *recon.RunResult, storePath string) {
	fmt.Printf("run_id=%s subjects=%d queryable=%d root_domains=%d assets=%d dedupe_rate=%.2f relations=%d truncated=%t duration=%s\n",
		result.RunID, len(result.Subjects), countQueryableSubjects(result.Subjects), len(result.RootDomains),
		result.AssetCount, result.DedupeRate, len(result.Relations), result.Truncated,
		result.FinishedAt.Sub(result.StartedAt).Round(time.Millisecond))
	for _, stage := range result.Stages {
		fmt.Printf("  %-17s %-9s %s\n", stage.Name, stage.Status, stage.Summary)
		for _, evidence := range stage.Evidence {
			fmt.Printf("    - %s %s outcome=%s count=%d\n", evidence.Kind, evidence.Source, evidence.Outcome, evidence.Count)
		}
	}
	for _, relation := range result.Relations {
		fmt.Printf("  relation %-18s %s <- %s confidence=%.2f\n", relation.Kind, relation.To, relation.From, relation.Confidence)
	}
	for _, uncertain := range result.Uncertain {
		if uncertain.Count > 0 {
			fmt.Printf("  uncertain [%s/%s] count=%d %s\n", uncertain.Stage, uncertain.Kind, uncertain.Count, uncertain.Detail)
			continue
		}
		fmt.Printf("  uncertain [%s/%s] %s\n", uncertain.Stage, uncertain.Kind, uncertain.Detail)
	}
	for _, step := range result.NextSteps {
		fmt.Printf("  next: %s\n", step)
	}
	if storePath != "" {
		fmt.Printf("运行记录：%s\n", storePath)
		return
	}
	fmt.Println("运行记录：没有配置持久化目录，这次运行只有终端输出")
}

func countQueryableSubjects(subjects []recon.Subject) int {
	count := 0
	for _, subject := range subjects {
		if subject.Status == recon.SubjectReady {
			count++
		}
	}
	return count
}

func companyUsage() {
	fmt.Fprint(os.Stderr, `企业工商与风险查询（风鸟上游）：

  unimap-cli company dimensions
      列出可查维度（版本号、中文名、上游已写明的字段）与尽调方案

  unimap-cli company query --company <中文企业名> --dimension <维度> [-c 配置]
  unimap-cli company query --entid <主体ID> --dimension <维度> [-c 配置]
      查一家企业的一个维度。给企业名会先做模糊搜索：候选唯一时自动选定，
      命中多家时以 outcome=ambiguous 返回候选列表，此时用其中一条的 entid
      再查一次，不要按简称猜。

      维度可写版本号（B1）、工具 id（biz_basic_info）、中文名（企业基本信息）
      或上游关键词里的说法（股东、老赖、限高）。
      --dimension due_diligence（尽调）会一次查完 11 个维度，结果在 dimensions
      里，逐维度失败的记在 failures 里。
      默认 B1。输出是 JSON（--format summary 换成一行摘要）。

  unimap-cli company page --url <爱企查公司详情页> [-c 配置]
      用本机已登录的浏览器 profile 打开爱企查公司详情页，读出页面自带的公开字段
      （名称、信用代码、法定代表人、注册资本、成立日期、地址、经营范围、行业、
      电话邮箱官网、简介、疑似最终受益人）。只接受 /company_detail_<pid> 地址：
      搜索页 /s?q= 在 headless 下必然撞上百度安全验证。股东、对外投资等在页签后面，
      需要点击才出数据，这里不做。需要配置 browser.enabled 与 browser.profile_dir。

  unimap-cli company search --url <爱企查搜索页> --content <抓下来的页面文件>
      解析你自己抓回来的爱企查搜索页（/s?q=<关键词>），把命中的公司列出来。
      页面必须由你用本机已登录的可见浏览器抓（Chrome MCP 的 chrome_navigate 打开
      搜索页，chrome_get_web_content 取内容，存成文件），因为这个子命令自己不发
      请求：搜索页在 headless 下必然撞上百度安全验证。搜品牌词比搜单位全名强得多，
      一次能带出一批同系公司。只收名字里带公司字样的条目，品牌与项目条目会被丢掉；
      outcome=no_entries 表示这一页没有能认出来的条目，那是不确定，不等于没有。
      没有命中条目时不报错，安全验证页才是错误。默认输出整份解析结果（--format
      summary 换一行摘要），--format subjects 只打种子数组——那个数组就是
      recon --list 的输入格式，可以直接接上：把 subjects 存成文件，再
      unimap-cli recon --list 那个文件。

凭据来自配置文件的 fengniao.api_key / fengniao.credentials，
命令行不接受凭据参数，密钥也不会写进日志。
`)
}

func runCompany(args []string) {
	if len(args) == 0 {
		companyUsage()
		os.Exit(1)
	}

	switch args[0] {
	case "dimensions":
		for _, dimension := range fengniao.AllDimensions() {
			fmt.Printf("%-4s %-24s %-6s %s\n", dimension.Version, dimension.ID, dimension.Group, dimension.Label)
			fmt.Printf("     %s\n", dimension.Notes)
			if len(dimension.Aliases) > 0 {
				fmt.Printf("     aliases: %s\n", strings.Join(dimension.Aliases, "、"))
			}
			for _, caveat := range dimension.Caveats {
				fmt.Printf("     ! %s\n", caveat)
			}
		}
		if profile, ok := fengniao.ParseProfile(fengniao.ProfileDueDiligence); ok {
			fmt.Printf("%-4s %-24s %-6s %s\n", profile.ID, "", "profile", profile.Label)
			for _, dimension := range profile.Dimensions {
				fmt.Printf("     %s %s\n", dimension.Version, dimension.Label)
			}
		}
		return
	case "query":
		fs := flag.NewFlagSet("company query", flag.ExitOnError)
		configPath := fs.String("c", "configs/config.yaml", "Config file path")
		company := fs.String("company", "", "Chinese company name (short or full)")
		entid := fs.String("entid", "", "subject id returned by a previous call")
		dimensionRaw := fs.String("dimension", "B1", "dimension: B1/B2/... or a tool id")
		format := fs.String("format", "json", "Output format: json or summary")
		_ = fs.Parse(args[1:])

		// 尽调方案要先于单个维度解析：它是"一次查多个维度"，不是某一个维度号。
		profile, isProfile := fengniao.ParseProfile(*dimensionRaw)
		var dimension fengniao.Dimension
		if !isProfile {
			var err error
			dimension, err = fengniao.ParseDimension(*dimensionRaw)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
		}
		if strings.TrimSpace(*company) == "" && strings.TrimSpace(*entid) == "" {
			fmt.Fprintln(os.Stderr, "Error: --company or --entid is required")
			companyUsage()
			os.Exit(1)
		}

		cfg, err := loadConfig(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		client := skillruntime.BuildFengniaoClient(cfg)
		if !client.IsEnabled() {
			fmt.Fprintln(os.Stderr, "Error: fengniao company query is not configured: set fengniao.enabled and a fengniao api key in the config file")
			os.Exit(1)
		}

		// 上游一次只答一个维度，本地给的预算是单次请求的预算，不是整条链路的；
		// 方案查询要连着问 11 个维度，所以按维度数放宽，否则后面几个必然超时。
		requestCount := 1
		if isProfile {
			requestCount = len(profile.Dimensions)
		}
		timeoutBudget := time.Duration(cfg.Fengniao.Timeout) * time.Second
		if timeoutBudget <= 0 {
			timeoutBudget = fengniao.DefaultTimeout
		}
		timeoutBudget *= time.Duration(requestCount)
		ctx, cancel := context.WithTimeout(context.Background(), timeoutBudget)
		defer cancel()

		var result *fengniao.QueryResult
		if isProfile {
			result, err = client.QueryProfile(ctx, fengniao.ProfileRequest{Keyword: *company, EntID: *entid, Profile: profile})
		} else {
			result, err = client.Query(ctx, fengniao.QueryRequest{Keyword: *company, EntID: *entid, Dimension: dimension})
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}

		if *format == "summary" {
			if isProfile {
				fmt.Printf("%s %s dimensions=%d failures=%d company=%s entid=%s key=%s\n",
					result.Outcome, result.Dimension, len(result.Dimensions), len(result.Failures),
					result.CompanyName, result.EntID, result.KeyID)
			} else {
				fmt.Printf("%s %s records=%d upstream_total=%d company=%s entid=%s key=%s\n",
					result.Outcome, result.Dimension, result.RecordCount, result.UpstreamTotal,
					result.CompanyName, result.EntID, result.KeyID)
			}
		} else {
			encoded, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(encoded))
		}

		switch result.Outcome {
		case fengniao.OutcomeAmbiguous:
			fmt.Fprintf(os.Stderr, "%d companies matched %q; pick one and re-run with --entid to query the dimension\n", len(result.Candidates), *company)
		case fengniao.OutcomeNoMatch:
			fmt.Fprintf(os.Stderr, "no company matched %q; the upstream index is Chinese-only, so pass a Chinese name\n", *company)
		}
		return
	case "search":
		fs := flag.NewFlagSet("company search", flag.ExitOnError)
		target := fs.String("url", "", "Aiqicha company search page URL")
		contentPath := fs.String("content", "", "File holding the page content you captured")
		format := fs.String("format", "json", "Output format: json, summary or subjects")
		_ = fs.Parse(args[1:])

		if strings.TrimSpace(*target) == "" {
			fmt.Fprintln(os.Stderr, "Error: --url is required")
			companyUsage()
			os.Exit(1)
		}
		if _, err := aiqicha.ValidateSearchURL(*target); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if strings.TrimSpace(*contentPath) == "" {
			fmt.Fprintln(os.Stderr, "Error: --content is required: 先用本机已登录的浏览器抓下这一页，把内容存成文件再交给这个子命令")
			companyUsage()
			os.Exit(1)
		}
		content, err := os.ReadFile(*contentPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}

		family, err := aiqicha.ParseSearch(string(content), *target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		switch *format {
		case "summary":
			fmt.Printf("outcome=%s keyword=%s hits=%d captured_from=%s logged_in=%v\n",
				family.Outcome, family.Keyword, len(family.Hits), family.CapturedFrom, family.LoggedIn)
			for _, hit := range family.Hits {
				fmt.Printf("  %s %s legal_person=%s\n", hit.Name, hit.Status, hit.LegalPerson)
			}
		case "subjects":
			// 只打种子：这个数组就是 recon --list 的输入格式，管道里能直接接上。
			encoded, err := json.MarshalIndent(skill.BrandSearchSubjects(family), "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(encoded))
		default:
			encoded, err := json.MarshalIndent(family, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(encoded))
		}
		return
	case "page":
		fs := flag.NewFlagSet("company page", flag.ExitOnError)
		configPath := fs.String("c", "configs/config.yaml", "Config file path")
		target := fs.String("url", "", "Aiqicha company detail page URL")
		format := fs.String("format", "json", "Output format: json or summary")
		timeout := fs.Int("timeout", 0, "override the configured browser timeout, in seconds")
		_ = fs.Parse(args[1:])

		if strings.TrimSpace(*target) == "" {
			fmt.Fprintln(os.Stderr, "Error: --url is required")
			companyUsage()
			os.Exit(1)
		}
		// 先把地址判掉再拉浏览器：地址不合规时不该先花一次抓取的时间。
		if _, err := aiqicha.ValidateCompanyURL(*target); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		cfg, err := loadConfig(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if *timeout > 0 {
			cfg.Browser.Timeout = *timeout
		}
		capturer := skillruntime.BuildBrowserCapturer(cfg)
		if status := capturer.Status(); !status.Available {
			fmt.Fprintf(os.Stderr, "Error: browser capture is not available: %s\n", status.Reason)
			os.Exit(1)
		}

		timeoutBudget := time.Duration(cfg.Browser.Timeout) * time.Second
		if timeoutBudget <= 0 {
			timeoutBudget = browser.DefaultTimeout
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeoutBudget)
		defer cancel()

		page, err := capturer.Capture(ctx, *target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		company, err := aiqicha.Parse(page.HTML, page.URL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}

		if *format == "summary" {
			fmt.Printf("%s %s unified_code=%s legal_person=%s status=%s logged_in=%v bytes=%d\n",
				company.PID, company.Name, company.UnifiedCode, company.LegalPerson, company.Status, company.LoggedIn, page.Bytes)
		} else {
			encoded, err := json.MarshalIndent(company, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(encoded))
		}
		if page.BudgetSkipped {
			fmt.Fprintln(os.Stderr, "budget skipped: 页面里有没结束的请求，这次直接取 load 之后的 DOM")
		}
		return
	default:
		companyUsage()
		os.Exit(1)
	}
}
