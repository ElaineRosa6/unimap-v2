package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/appversion"
	"github.com/ElaineRosa6/unimap-v2/internal/auth"
	"github.com/ElaineRosa6/unimap-v2/internal/config"
	"github.com/ElaineRosa6/unimap-v2/internal/logger"
	skillruntime "github.com/ElaineRosa6/unimap-v2/internal/runtime"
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

	// 配置读到了就按 logging 段重新装一遍日志：文件输出、轮转、异步都从那里来，
	// 每个字段没写时回落对应的 LOG_* 环境变量。上面那次 InitFromEnv 只写标准输出，
	// 它存在的意义是让"配置读失败"也有统一格式的输出。
	logger.Init(skillruntime.ConfiguredLoggerConfig(cfg, "unimap-web", appversion.Short()))

	p := *port
	if p == 0 {
		p = cfg.Web.Port
	}
	if p == 0 {
		p = 8449
	}

	// key 与 secret 必须配对：store 里已有 key 却没配持久 secret 时拒绝启动，
	// 否则所有已签发的 key 都会变成"永远 401"的死配置，而服务端只会回
	// unauthorized，不会告诉你 secret 每个进程都不一样。
	apiKeyStore := cfg.Web.Auth.APIKeyStore
	if apiKeyStore == "" {
		apiKeyStore = config.DefaultAPIKeyStorePath
	}
	if err := auth.CheckHMACSecretPrecondition(apiKeyStore); err != nil {
		fmt.Fprintf(os.Stderr, "Refusing to start: %v\n", err)
		os.Exit(1)
	}

	srv, err := web.NewServer(p, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create server: %v\n", err)
		os.Exit(1)
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		defer signal.Stop(sigCh)
		sig := <-sigCh
		logger.Infof("Received signal %v, shutting down...", sig)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Errorf("Shutdown error: %v", err)
		}
	}()

	logger.Infof("Starting UniMap v2 on port %d", p)
	if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Errorf("Server error: %v", err)
		os.Exit(1)
	}
	<-shutdownDone
}
