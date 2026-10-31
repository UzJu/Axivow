package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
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
		case "version", "--version", "-v":
			fmt.Printf("Axivow Agent %s\n", version)
			return
		}
	}
	runDaemon()
}

// runHookCommand 是 Claude Code Settings Hook 的同步入口：读 stdin 事件、本地决策、写 stdout。
func runHookCommand(args []string) {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	_ = fs.String("agent", "claude-code", "产品 ID")
	_ = fs.String("event", "", "原生事件名")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	// 默认 Observe（不阻断）。平台策略经本地缓存/下发后替换此处。
	policy := runtime.Policy{Version: "local-default", Mode: runtime.ModeObserve}
	if err := claudecode.HandleHook(os.Stdin, os.Stdout, policy); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Hook：", err)
		os.Exit(1)
	}
}

// runManageCommand 安装/卸载 Settings Hook。
func runManageCommand(cmd string, args []string) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	settings := fs.String("settings", "", "Claude Code settings.json 路径")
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
	if cmd == "install" {
		err = claudecode.Install(settingsPath, exePath)
	} else {
		err = claudecode.Uninstall(settingsPath, exePath)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(1)
	}
	fmt.Printf("已%s Claude Code Hook：%s\n", map[string]string{"install": "安装到", "uninstall": "从移除"}[cmd], settingsPath)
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

	if err := app.New(logger, version, cfg).Run(ctx); err != nil {
		logger.Error("Agent 退出", "error", err)
		os.Exit(1)
	}
}
