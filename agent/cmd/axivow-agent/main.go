package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			runHookCommand(os.Args[2:])
			return
		case "install", "uninstall":
			runManageCommand(os.Args[1], os.Args[2:])
			return
		case "enroll":
			runEnrollCommand(os.Args[2:])
			return
		case "version", "--version", "-v":
			fmt.Printf("Axivow Agent %s\n", version)
			return
		}
	}
	runDaemon()
}

// runHookCommand 是 Claude Code Settings Hook 的同步入口：读 stdin 事件、本地决策、写 stdout。
// 使用 daemon 写入的本地策略缓存；缓存缺失时回退 Observe（不改变行为）。
func runHookCommand(args []string) {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	_ = fs.String("agent", "claude-code", "产品 ID")
	_ = fs.String("event", "", "原生事件名")
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	policy := runtime.DefaultObservePolicy()
	spoolPath := ""
	if cfg, err := config.Load(*configPath); err == nil {
		policy = runtime.LoadPolicy(cfg.PolicyCachePath())
		spoolPath = cfg.EventSpoolPath()
	}
	if err := claudecode.HandleHook(os.Stdin, os.Stdout, policy, spoolPath); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Hook：", err)
		os.Exit(1)
	}
}

// runManageCommand 安装/卸载 Settings Hook。
func runManageCommand(cmd string, args []string) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	settings := fs.String("settings", "", "Claude Code settings.json 路径")
	configFlag := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(1)
	}
	exePath, err := filepath.Abs(exe)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(1)
	}
	settingsPath := *settings
	if settingsPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Axivow：", err)
			os.Exit(1)
		}
		settingsPath = filepath.Join(home, ".claude", "settings.json")
	}
	configPath := *configFlag
	if configPath == "" {
		configPath = "configs/agent.yaml"
	}
	configAbs, absErr := filepath.Abs(configPath)
	if absErr != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", absErr)
		os.Exit(1)
	}
	if cmd == "install" {
		err = claudecode.Install(settingsPath, exePath, configAbs)
	} else {
		err = claudecode.Uninstall(settingsPath, exePath, configAbs)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(1)
	}
	fmt.Printf("已%s Claude Code Hook：%s\n", map[string]string{"install": "安装到", "uninstall": "从移除"}[cmd], settingsPath)
}

// runEnrollCommand 执行一次性注册：从 stdin 读注册码，生成密钥/CSR，换取设备证书并保存。
func runEnrollCommand(args []string) {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	identityDir := fs.String("identity-dir", enrollment.DefaultIdentityDir(), "身份材料目录")
	caFile := fs.String("ca-file", "", "部署的 Agent CA 证书 PEM（安装器提供）")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(2)
	}
	code, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：读取注册码失败", err)
		os.Exit(1)
	}
	codeStr := strings.TrimSpace(string(code))
	if codeStr == "" {
		fmt.Fprintln(os.Stderr, "Axivow：请通过 stdin 提供一次性注册码")
		os.Exit(2)
	}
	var caPEM []byte
	if *caFile != "" {
		caPEM, err = os.ReadFile(*caFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Axivow：读取 CA 文件失败", err)
			os.Exit(1)
		}
	}
	hostname, _ := os.Hostname()
	identity, err := enrollment.Run(context.Background(), cfg.Backend.Endpoint, codeStr, version, hostname, *identityDir, caPEM)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：注册失败：", enrollment.DescribeTLS(err))
		os.Exit(1)
	}
	fmt.Printf("注册成功：endpoint_id=%s installation_id=%s\n", identity.EndpointID, identity.InstallationID)
}

func runDaemon() {
	configPath := flag.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.New(logger, version, cfg, *configPath).Run(ctx); err != nil {
		logger.Error("Agent 退出", "error", err)
		os.Exit(1)
	}
}
