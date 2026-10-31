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
	"github.com/UzJu/Axivow/agent/internal/platform"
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
		case "purge":
			runPurgeCommand(os.Args[2:])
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
	agentInstanceID := ""
	if cfg, err := config.Load(*configPath); err == nil {
		policy = runtime.LoadPolicy(cfg.PolicyCachePath())
		spoolPath = cfg.EventSpoolPath()
		if id, err := os.ReadFile(filepath.Join(cfg.IdentityDirPath(), "installation.id")); err == nil {
			agentInstanceID = strings.TrimSpace(string(id))
		}
	}
	if err := claudecode.HandleHook(os.Stdin, os.Stdout, policy, spoolPath, agentInstanceID); err != nil {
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

// runEnrollCommand 执行一次性注册：从 stdin 读注册码，换取 Agent Bearer 令牌并保存。
func runEnrollCommand(args []string) {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	identityDir := fs.String("identity-dir", enrollment.DefaultIdentityDir(), "身份材料目录")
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
	hostname, _ := os.Hostname()
	identity, err := enrollment.Run(context.Background(), cfg.Backend.Endpoint, codeStr, version, hostname, *identityDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：注册失败：", err)
		os.Exit(1)
	}
	fmt.Printf("注册成功：endpoint_id=%s installation_id=%s\n", identity.EndpointID, identity.InstallationID)
}

// runPurgeCommand performs a complete, Axivow-owned uninstall: Claude Code
// hooks and Mods, the system service, identity material, spool and cache. It
// never touches unrelated user configuration or data.
func runPurgeCommand(args []string) {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	settings := fs.String("settings", "", "Claude Code settings.json 路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(2)
	}
	exe, _ := os.Executable()
	settingsPath := *settings
	if settingsPath == "" {
		home, _ := os.UserHomeDir()
		settingsPath = filepath.Join(home, ".claude", "settings.json")
	}
	configAbs, _ := filepath.Abs(*configPath)

	failures := 0
	step := func(name string, err error) {
		if err != nil {
			failures++
			fmt.Printf("  部分失败 %s：%v\n", name, err)
			return
		}
		fmt.Printf("  已清理 %s\n", name)
	}
	fmt.Println("Axivow Agent 卸载：")
	step("Claude Code Hook", claudecode.Uninstall(settingsPath, exe, configAbs))
	home, _ := os.UserHomeDir()
	step("Claude Code Mods", claudecode.UninstallMods(filepath.Join(home, ".claude")))
	step("系统服务", platform.RemoveService())
	step("身份材料", os.RemoveAll(cfg.IdentityDirPath()))
	step("事件队列", os.RemoveAll(filepath.Join(filepath.Dir(cfg.PolicyCachePath()), "queue")))
	step("事件缓冲文件", os.Remove(cfg.EventSpoolPath()))
	step("策略缓存", os.Remove(cfg.PolicyCachePath()))
	if failures > 0 {
		fmt.Printf("卸载完成，但有 %d 项失败；请按上面提示手工处理。\n", failures)
		os.Exit(1)
	}
	fmt.Println("卸载完成。用户 Skill、MCP、其他插件与项目代码未受影响。")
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
