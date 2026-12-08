package main

// system-install / system-uninstall：由 root 机器服务安装/卸载 Codex 系统托管
// hooks（/etc/codex/hooks.json）。这两个子命令只在 integrations.codex.scope
// = system 时动作；user scope 打印 skipped 并退出 0。Windows 明确报错。
//
// 使用方式：
//   axivow-agent system-install --config /etc/axivow/agent.yaml
//   axivow-agent system-uninstall --config /etc/axivow/agent.yaml

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

func runSystemCommand(cmd string, args []string) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if err := codex.SystemHooksSupported(); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(1)
	}
	if !processIsRoot() {
		fmt.Fprintln(os.Stderr, "Axivow:", cmd, "必须以 root 运行（系统托管 hooks 写入 /etc/codex）")
		os.Exit(1)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	if !integration.IsSystemScope(cfg.Integrations.Codex.Scope) {
		fmt.Printf("Codex 系统托管 hooks：skipped（integrations.codex.scope=%s，不是 system）\n", cfg.Integrations.Codex.Scope)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(1)
	}
	exePath, err := filepath.Abs(exe)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(1)
	}
	opts, err := codex.DefaultSystemHooksOptions(exePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(1)
	}
	opts.Timeouts = codex.HookTimeouts{
		Normal: cfg.Integrations.Codex.HookTimeoutSeconds,
		Short:  cfg.Integrations.Codex.HookTimeoutShortSeconds,
	}
	if cmd == "system-install" {
		state, err := codex.InstallSystemHooks(opts)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Axivow: 安装 Codex 系统托管 hooks 失败：", err)
			os.Exit(1)
		}
		fmt.Println("Codex 系统托管 hooks：installed")
		fmt.Printf("  hooks    %s\n", state.HooksPath)
		fmt.Printf("  wrapper  %s\n", state.WrapperPath)
		fmt.Printf("  state    %s\n", opts.StatePath)
		fmt.Println("  trust    managed（Codex 不需要用户逐条审核）")
		return
	}
	if err := codex.UninstallSystemHooks(opts); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: 卸载 Codex 系统托管 hooks 失败：", err)
		os.Exit(1)
	}
	fmt.Println("Codex 系统托管 hooks：uninstalled")
}
