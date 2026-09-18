package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
	"github.com/ElaineRosa6/unimap-v2/web"
)

func main() {
	showVersion := flag.Bool("version", false, "print version and build metadata without loading config")
	configPath := flag.String("config", "configs/config.clean.yaml", "path to config file")
	port := flag.Int("port", 0, "server port (overrides config)")
	flag.Parse()
	if *showVersion {
		fmt.Println("unimap-web " + appversion.Full())
		return
	}

	// 先起日志再读配置：配置错误也要有统一格式的输出。logger 写标准输出，
	// CLI 不初始化它，避免污染 CLI 的数据输出。
	logger.InitFromEnv("unimap-web", appversion.Short())
	defer func() { _ = logger.Sync() }()

	cfgManager := config.NewManager(*configPath)
	if err := cfgManager.Load(); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		os.Exit(1)
	}

	cfg := cfgManager.GetConfig()

	p := *port
	if p == 0 {
		p = cfg.Web.Port
	}
	if p == 0 {
		p = 8449
	}

	srv, err := web.NewServer(p, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create server: %v\n", err)
		os.Exit(1)
	}

	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		sig := <-sigCh
		logger.Infof("Received signal %v, shutting down...", sig)
		srv.Shutdown(nil)
	}()

	logger.Infof("Starting UniMap v2 on port %d", p)
	if err := srv.Start(); err != nil {
		logger.Errorf("Server error: %v", err)
		os.Exit(1)
	}
}
