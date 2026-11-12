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
	"strings"
	"syscall"

	"github.com/UzJu/Axivow/backend/internal/app"
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/admin"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func main() {
	configPath := flag.String("config", "configs/backend.yaml", "YAML 配置文件路径")
	resetAdmin := flag.String("reset-admin-password", "", "一次性重置指定账号密码并强制改密后退出（离线恢复）")
	reencryptGatewaySecrets := flag.Bool("reencrypt-gateway-secrets", false, "一次性重加密 Gateway 旧密文（Provider 凭证、trace 正文、请求记录）后退出")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}

	if *reencryptGatewaySecrets {
		pgCfg := postgres.Config{
			Host:     cfg.Database.Host,
			Port:     cfg.Database.Port,
			Database: cfg.Database.Name,
			User:     cfg.Database.User,
			Password: cfg.Database.Password,
			SSLMode:  cfg.Database.SSLMode,
		}
		stats, err := admin.RunReencryptLegacy(context.Background(), pgCfg.DSN(), cfg.Gateway.KEKPath, cfg.Gateway.PreviousKEKPath)
		if err != nil {
			logger.Error("重加密 Gateway 旧密文失败", "error", err)
			os.Exit(1)
		}
		fmt.Printf("重加密完成：provider 凭证 moved=%d skipped=%d failed=%d；trace 正文 moved=%d skipped=%d failed=%d；请求记录 moved=%d skipped=%d failed=%d\n",
			stats.ProviderCredentials.Moved, stats.ProviderCredentials.Skipped, stats.ProviderCredentials.Failed,
			stats.TraceContent.Moved, stats.TraceContent.Skipped, stats.TraceContent.Failed,
			stats.RequestLogs.Moved, stats.RequestLogs.Skipped, stats.RequestLogs.Failed)
		if len(stats.FailedSamples) > 0 {
			fmt.Printf("失败样本（ID 已截断，可能不完整）：%s\n", strings.Join(stats.FailedSamples, ", "))
		}
		if stats.Failed() > 0 {
			os.Exit(1)
		}
		return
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
