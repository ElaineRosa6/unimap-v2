package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/enginestatus"
	"github.com/ElaineRosa6/unimap-v2/internal/executor"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
	"github.com/ElaineRosa6/unimap-v2/internal/service"
	"github.com/ElaineRosa6/unimap-v2/internal/snapshot"
)

// runCall 是通用动词入口：一条命令跑任意已注册技能，参数就是 JSON 对象。
//
// 为什么不为每个工具写子命令：技能表在服务端只有一份（14 个起，具体取决于
// 配置开了哪些通道）。CLI 逐个跟写就成了第二份清单，迟早漂——而 MCP 那边看到
// 的是注册表，两边一旦不一致，调用方只会得到"工具不存在"。
func runCall(args []string) {
	fs := flag.NewFlagSet("call", flag.ExitOnError)
	argsJSON := fs.String("args", "{}", "tool arguments as a JSON object")
	outDir := fs.String("out", "", "write a snapshot (raw.json + manifest.json) into this directory")
	configPath := fs.String("c", "configs/config.yaml", "config file path")
	timeout := fs.Int("timeout", 600, "timeout seconds")

	// 工具名优先：`call <tool> -args ...` 比 `call -args ... <tool>` 自然得多。
	// Go 的 flag 解析遇到第一个非 flag 就停，所以先把名字摘出来再解析其余参数。
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name = args[0]
		args = args[1:]
	}
	_ = fs.Parse(args)
	if name == "" && fs.NArg() == 1 {
		name = fs.Arg(0)
	}
	if name == "" || fs.NArg() > 1 {
		fmt.Fprintln(os.Stderr, `Usage: unimap-cli call <tool> [-args '<json object>'] [-c 配置] [--out 目录]

  unimap-cli call query_assets -args '{"query":"title=login","engines":["fofa"]}'
  unimap-cli call self_check
  unimap-cli call query_company -args '{"company":"某某公司","dimension":"B1"}'
  unimap-cli call query_assets -args '{"query":"title=login"}' --out ./snapshots

可用工具见 unimap-cli doctor 的"已注册技能"一行。`)
		os.Exit(1)
	}

	var params map[string]interface{}
	if err := json.Unmarshal([]byte(*argsJSON), &params); err != nil {
		fmt.Fprintf(os.Stderr, "Error: -args 必须是 JSON 对象: %v\n", err)
		os.Exit(1)
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	registry, err := skillruntime.BuildSkillRegistryFromConfig(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: assemble skills: %v\n", err)
		os.Exit(1)
	}
	tool, err := registry.Get(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n可用工具: %s\n", err, strings.Join(registry.List(), ", "))
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeout)*time.Second)
	defer cancel()
	result, err := tool.Execute(ctx, params)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: encode result: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(encoded))

	// 顺带把这个工具真实跑出来的引擎结局记进账本：`engines` 下次就能报
	// "上次上游怎么回的"，而不是只有"配没配"。
	recordSkillEngineOutcomes(cfg, result)

	if *outDir != "" {
		record, err := snapshot.Write(*outDir, name, params, result)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: snapshot: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "snapshot: %s\n  sha256: %s\n  bytes: %d\n",
			record.RawPath, record.RawSHA256, record.RawBytes)
	}
}

// queryHistoryDir 返回账本根目录；persistence 关掉时返回空串（账本不启用）。
func queryHistoryDir(cfg *config.Config) string {
	if cfg == nil || !cfg.Persistence.Enabled {
		return ""
	}
	return cfg.Persistence.Directory
}

func recordSkillEngineOutcomes(cfg *config.Config, result any) {
	if cfg == nil || result == nil {
		return
	}
	if resp, ok := result.(*service.QueryResponse); ok {
		recordEngineOutcomes(cfg, resp)
		return
	}
	m, ok := result.(map[string]interface{})
	if !ok {
		return
	}
	sources, ok := m["sources"].(map[string]executor.EngineResultStats)
	if !ok {
		return
	}
	store := enginestatus.NewStore(queryHistoryDir(cfg))
	if store == nil {
		return
	}
	for name, stats := range sources {
		store.Record(name, stats.Error == "", stats.Error)
	}
}

// recordEngineOutcomes 把一次查询里每台引擎的真实结局写进账本。
//
// 为什么需要：`engines` 只能报"凭据槽位配了"，配了不等于上游认（实测
// daydaymap 报 usable、上游回 api code 2001）。有这份记录之后，最近一次
// 真实结局会出现 next 次 engines 输出里。
func recordEngineOutcomes(cfg *config.Config, resp *service.QueryResponse) {
	if cfg == nil || resp == nil {
		return
	}
	store := enginestatus.NewStore(queryHistoryDir(cfg))
	if store == nil {
		return
	}
	for name, stats := range resp.DetailedEngineStats {
		if stats == nil {
			continue
		}
		store.Record(name, stats.Error == "", stats.Error)
	}
}

// printEngineHistory 打印最近一次真实结局。
//
// 缺失要说清楚：persistence 关掉时这一列没有数据，不等于引擎可用。
func printEngineHistory(cfg *config.Config) {
	store := enginestatus.NewStore(queryHistoryDir(cfg))
	if store == nil {
		fmt.Println("（persistence 关闭：没有历史结局可报，这不等于引擎可用）")
		return
	}
	entries, err := store.Load()
	if err != nil {
		fmt.Printf("（读 %s 失败：%v）\n", enginestatus.FileName, err)
		return
	}
	if len(entries) == 0 {
		fmt.Println("（还没有真实结局：这一列空表示没查过，不表示可用）")
		return
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	fmt.Printf("\n%-12s %-20s %-20s %-6s %s\n", "ENGINE", "LAST OK", "LAST ERROR", "FAILS", "LAST ERROR TEXT")
	for _, name := range names {
		entry := entries[name]
		lastOK := orDash(entry.LastOKAt)
		lastErr := orDash(entry.LastErrorAt)
		text := entry.LastError
		if text == "" {
			text = "-"
		}
		if len(text) > 90 {
			text = text[:90] + "…"
		}
		fmt.Printf("%-12s %-20s %-20s %-6d %s\n", entry.Engine, lastOK, lastErr, entry.Failures, text)
	}
	fmt.Println("（来自 engine_status.json：真实请求的结局，不是配置检查）")
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
