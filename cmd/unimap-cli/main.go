package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/engine"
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
		fmt.Fprintf(os.Stderr, "Subcommands: engines, tools, quota, apikey, version\n")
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
