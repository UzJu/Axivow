package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/sandbox/manager"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

type configuration struct {
	Listen                    string          `yaml:"listen"`
	CertFile                  string          `yaml:"cert_file"`
	KeyFile                   string          `yaml:"key_file"`
	ClientCAFile              string          `yaml:"client_ca_file"`
	Database                  databaseConfig  `yaml:"database"`
	WorkerClientTimeoutSecond int             `yaml:"worker_client_timeout_seconds"`
	Scheduling                scheduling      `yaml:"scheduling"`
	Retention                 retentionConfig `yaml:"retention"`
}

type databaseConfig struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	Name         string `yaml:"name"`
	User         string `yaml:"user"`
	PasswordFile string `yaml:"password_file"`
	SSLMode      string `yaml:"ssl_mode"`
}

type scheduling struct {
	MaxSandboxesPerOrg       int `yaml:"max_sandboxes_per_org"`
	ReconcileIntervalSeconds int `yaml:"reconcile_interval_seconds"`
	MaxPersistentPerOrg      int `yaml:"max_persistent_per_org"`
	MaxPersistentWorkspaceMB int `yaml:"max_persistent_workspace_mb_per_org"`
	SessionIdleSeconds       int `yaml:"session_idle_timeout_seconds"`
}

type retentionConfig struct {
	ExecutionDays int `yaml:"execution_days"`
	NetworkDays   int `yaml:"network_days"`
	LifecycleDays int `yaml:"lifecycle_days"`
}

func loadConfiguration(path string) (configuration, error) {
	f, err := os.Open(path)
	if err != nil {
		return configuration{}, err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	var cfg configuration
	if err := dec.Decode(&cfg); err != nil {
		return configuration{}, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return configuration{}, errors.New("配置文件只能包含一个 YAML 文档")
	}
	base := filepath.Dir(path)
	cfg.CertFile = resolve(base, cfg.CertFile)
	cfg.KeyFile = resolve(base, cfg.KeyFile)
	cfg.ClientCAFile = resolve(base, cfg.ClientCAFile)
	cfg.Database.PasswordFile = resolve(base, cfg.Database.PasswordFile)
	if cfg.Listen == "" || cfg.CertFile == "" || cfg.KeyFile == "" || cfg.ClientCAFile == "" {
		return configuration{}, errors.New("listen、cert_file、key_file、client_ca_file 必填")
	}
	if cfg.Database.Host == "" || cfg.Database.Name == "" || cfg.Database.User == "" || cfg.Database.PasswordFile == "" {
		return configuration{}, errors.New("database host/name/user/password_file 必填")
	}
	if cfg.WorkerClientTimeoutSecond < 10 || cfg.WorkerClientTimeoutSecond > 600 {
		return configuration{}, errors.New("worker_client_timeout_seconds 必须在 10 到 600 之间")
	}
	if cfg.Scheduling.ReconcileIntervalSeconds < 5 || cfg.Scheduling.ReconcileIntervalSeconds > 300 {
		return configuration{}, errors.New("reconcile_interval_seconds 必须在 5 到 300 之间")
	}
	if cfg.Scheduling.MaxSandboxesPerOrg < 1 || cfg.Scheduling.MaxSandboxesPerOrg > 5000 {
		return configuration{}, errors.New("max_sandboxes_per_org 必须在 1 到 5000 之间")
	}
	if cfg.Retention.ExecutionDays == 0 {
		cfg.Retention.ExecutionDays = 30
	}
	if cfg.Retention.NetworkDays == 0 {
		cfg.Retention.NetworkDays = 30
	}
	if cfg.Retention.LifecycleDays == 0 {
		cfg.Retention.LifecycleDays = 90
	}
	for name, days := range map[string]int{
		"execution_days": cfg.Retention.ExecutionDays,
		"network_days":   cfg.Retention.NetworkDays,
		"lifecycle_days": cfg.Retention.LifecycleDays,
	} {
		if days < 1 || days > 3650 {
			return configuration{}, fmt.Errorf("retention.%s 必须在 1 到 3650 之间", name)
		}
	}
	return cfg, nil
}

func resolve(base, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

func main() {
	configPath := flag.String("config", "configs/sandbox-manager.yaml", "YAML 配置文件路径")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfiguration(*configPath)
	if err != nil {
		logger.Error("加载 Sandbox Manager 配置失败", "error", err)
		os.Exit(2)
	}
	password, err := os.ReadFile(cfg.Database.PasswordFile)
	if err != nil {
		logger.Error("读取数据库密码失败", "error", err)
		os.Exit(2)
	}
	if u, err := url.Parse("https://" + cfg.Listen); err != nil || u.Host == "" {
		logger.Error("listen 地址无效", "error", err)
		os.Exit(2)
	}
	db, err := postgres.New(context.Background(), postgres.Config{
		Host: cfg.Database.Host, Port: cfg.Database.Port, Database: cfg.Database.Name,
		User: cfg.Database.User, Password: strings.TrimSpace(string(password)), SSLMode: cfg.Database.SSLMode,
	})
	if err != nil {
		logger.Error("连接数据库失败", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	var migrated bool
	if err := db.Pool().QueryRow(context.Background(),
		"SELECT to_regclass('sandbox.sandboxes') IS NOT NULL").Scan(&migrated); err != nil || !migrated {
		logger.Error("sandbox schema 未迁移；先启动 Backend API 或 Worker 应用迁移", "error", err)
		os.Exit(1)
	}
	pool, err := manager.NewHTTPWorkerPool(manager.WorkerTLSConfig{
		CAFile: cfg.ClientCAFile, CertFile: cfg.CertFile, KeyFile: cfg.KeyFile,
		Timeout: time.Duration(cfg.WorkerClientTimeoutSecond) * time.Second,
	})
	if err != nil {
		logger.Error("初始化 Worker 客户端失败", "error", err)
		os.Exit(1)
	}
	svc := manager.NewService(logger, db, pool, manager.Options{
		MaxPersistentPerOrg:            cfg.Scheduling.MaxPersistentPerOrg,
		MaxPersistentWorkspaceMBPerOrg: int64(cfg.Scheduling.MaxPersistentWorkspaceMB),
		SessionIdleTimeout:             time.Duration(cfg.Scheduling.SessionIdleSeconds) * time.Second,
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workers, err := db.ListWorkers(ctx)
	if err != nil {
		logger.Error("读取已有 Worker 失败", "error", err)
		os.Exit(1)
	}
	for _, w := range workers {
		if w.Address != "" {
			_ = pool.Upsert(w)
		}
	}
	server, err := manager.NewServer(manager.ServerConfig{
		Listen: cfg.Listen, CertFile: cfg.CertFile, KeyFile: cfg.KeyFile, ClientCAFile: cfg.ClientCAFile,
	}, svc)
	if err != nil {
		logger.Error("初始化 Manager TLS 失败", "error", err)
		os.Exit(1)
	}
	go func() {
		logger.Info("Sandbox Manager 启动", "listen", cfg.Listen)
		if err := server.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("Sandbox Manager 退出", "error", err)
			stop()
		}
	}()
	interval := time.Duration(cfg.Scheduling.ReconcileIntervalSeconds) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
			return
		case <-ticker.C:
			if err := svc.Reconcile(ctx); err != nil {
				logger.Warn("Sandbox 对账失败", "error", err)
			}
			if err := db.ReapRetention(ctx, cfg.Retention.ExecutionDays,
				cfg.Retention.NetworkDays, cfg.Retention.LifecycleDays); err != nil {
				logger.Warn("Sandbox 保留期清理失败", "error", err)
			}
		}
	}
}

var _ = fmt.Sprintf
