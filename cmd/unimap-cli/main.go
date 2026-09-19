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
	"github.com/ElaineRosa6/unimap-v2/internal/fengniao"
	"github.com/ElaineRosa6/unimap-v2/internal/pdtools"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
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
		fmt.Fprintf(os.Stderr, "Subcommands: engines, tools, quota, apikey, browser, company, version\n")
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

	resp, err := executeQuery(ctx, registry, queries, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if *format == "json" {
		json.NewEncoder(os.Stdout).Encode(resp)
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
	manager.Sync()
	fmt.Println(key.Key)
}

func executeQuery(ctx context.Context, registry *engine.EngineRegistry, queries map[string]string, limit int) (*service.QueryResponse, error) {
	return service.NewV2QueryService(registry).ExecuteNativeQuery(ctx, queries, limit)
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

func runEngines(args []string) {
	fs := flag.NewFlagSet("engines", flag.ExitOnError)
	configPath := fs.String("c", "configs/config.yaml", "Config file path")
	fs.Parse(args)
	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	type info struct {
		Name    string
		Enabled bool
		HasKey  bool
	}
	engines := []info{
		{"fofa", cfg.Engines.Fofa.Enabled, cfg.Engines.Fofa.APIKey != ""},
		{"hunter", cfg.Engines.Hunter.Enabled, cfg.Engines.Hunter.APIKey != ""},
		{"zoomeye", cfg.Engines.Zoomeye.Enabled, cfg.Engines.Zoomeye.APIKey != ""},
		{"quake", cfg.Engines.Quake.Enabled, cfg.Engines.Quake.APIKey != ""},
		{"shodan", cfg.Engines.Shodan.Enabled, cfg.Engines.Shodan.APIKey != ""},
	}
	fmt.Printf("%-12s %-10s %-10s\n", "ENGINE", "ENABLED", "API_KEY")
	for _, e := range engines {
		fmt.Printf("%-12s %-10v %-10v\n", e.Name, e.Enabled, e.HasKey)
	}
}

func runTools(args []string) {
	fs := flag.NewFlagSet("tools", flag.ExitOnError)
	fs.Parse(args)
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
	fs.Parse(args)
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
		}
		fmt.Printf("%-12s %-10v %-15s\n", name, q.HasAPIKey, balance)
	}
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
		fs.Parse(args[1:])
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
		fs.Parse(args[1:])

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
		fs.Parse(args[1:])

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
	case "page":
		fs := flag.NewFlagSet("company page", flag.ExitOnError)
		configPath := fs.String("c", "configs/config.yaml", "Config file path")
		target := fs.String("url", "", "Aiqicha company detail page URL")
		format := fs.String("format", "json", "Output format: json or summary")
		timeout := fs.Int("timeout", 0, "override the configured browser timeout, in seconds")
		fs.Parse(args[1:])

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
