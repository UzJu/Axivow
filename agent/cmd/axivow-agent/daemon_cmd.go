package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
)

func runDaemon(args []string) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}
	// SCM 会丢弃服务进程的 stdout；服务模式下同时写入策略缓存目录旁的
	// agent.log。文件打开失败只退回 stdout，不阻止服务启动。
	if isWindowsServiceMode() {
		if serviceLogger, closeLog, logErr := newServiceLogger(cfg); logErr == nil {
			logger = serviceLogger
			defer closeLog()
		} else {
			logger.Warn("服务日志文件不可写，退回标准输出", "error", logErr)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	run := func(ctx context.Context) error {
		return app.New(logger, version, cfg, *configPath).Run(ctx)
	}
	if served, err := runWindowsService(serviceName, logger, run); served {
		if err != nil {
			logger.Error("Windows 服务退出", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(ctx); err != nil {
		logger.Error("Agent 退出", "error", err)
		os.Exit(1)
	}
}
