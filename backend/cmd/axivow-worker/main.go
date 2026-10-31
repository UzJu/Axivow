package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/UzJu/Axivow/backend/internal/app"
	"github.com/UzJu/Axivow/backend/internal/config"
)

func main() {
	configPath := flag.String("config", "configs/backend.yaml", "YAML 配置文件路径")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.RunWorker(ctx, logger, cfg); err != nil {
		logger.Error("Backend Worker 退出", "error", err)
		os.Exit(1)
	}
}
