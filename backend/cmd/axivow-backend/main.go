package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/UzJu/Axivow/backend/internal/app"
	"github.com/UzJu/Axivow/backend/internal/config"
)

func main() {
	configPath := flag.String("config", "configs/backend.yaml", "YAML 配置文件路径")
	resetAdmin := flag.String("reset-admin-password", "", "一次性重置指定账号密码并强制改密后退出（离线恢复）")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}

	if *resetAdmin != "" {
		password, err := randomPassword()
		if err != nil {
			logger.Error("生成一次性密码失败", "error", err)
			os.Exit(1)
		}
		if _, err := app.ResetAdminPassword(context.Background(), logger, cfg, *resetAdmin, password); err != nil {
			logger.Error("重置密码失败", "error", err)
			os.Exit(1)
		}
		fmt.Printf("已重置账号 %s 的密码。一次性密码（仅显示一次，登录后强制修改）：%s\n", *resetAdmin, password)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.RunAPI(ctx, logger, cfg); err != nil {
		logger.Error("Backend API 退出", "error", err)
		os.Exit(1)
	}
}

func randomPassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
