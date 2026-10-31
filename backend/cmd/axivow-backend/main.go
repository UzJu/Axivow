package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/UzJu/Axivow/backend/internal/app"
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

func main() {
	configPath := flag.String("config", "configs/backend.yaml", "YAML 配置文件路径")
	initCA := flag.Bool("init-ca", false, "一次性生成并持久化 Agent CA 后退出（不覆盖已有 CA）")
	flag.Parse()

	if *initCA {
		certPath, keyPath, err := config.LoadAgentCAPaths(*configPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Axivow Backend：", err)
			os.Exit(2)
		}
		if err := identity.GenerateCAFile(certPath, keyPath); err != nil {
			fmt.Fprintln(os.Stderr, "Axivow Backend：", err)
			os.Exit(1)
		}
		fmt.Printf("已生成 Agent CA：cert=%s key=%s\n", certPath, keyPath)
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.RunAPI(ctx, logger, cfg); err != nil {
		logger.Error("Backend API 退出", "error", err)
		os.Exit(1)
	}
}
