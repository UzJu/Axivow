package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

// runManageCommand 安装/卸载各 AI 产品的 Axivow 接入组件（默认全部已知产品）。
func runManageCommand(cmd string, args []string) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	settings := fs.String("settings", "", "产品配置文件覆盖路径（Claude Code 为 settings.json）")
	configFlag := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	modsState := fs.String("mods-state", "", "产品状态文件覆盖路径（Claude Code Mods bridge；仅 install 使用）")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔；默认全部）")
	all := fs.Bool("all", false, "处理全部已知产品")
	allUsers := fs.Bool("all-users", false, "以机器服务身份为所有已检测用户安装/修复集成（需要 root/管理员）")
	ifDue := fs.Bool("if-due", false, "配合 --all-users：未到 integrations.user_repair_interval_seconds 时直接退出")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if cmd == "uninstall" {
		if err := checkLocalUninstall(cmd); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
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
	processHome, _ := os.UserHomeDir()
	configPath := *configFlag
	if configPath == "" {
		configPath = "configs/agent.yaml"
	}
	configAbs, absErr := filepath.Abs(configPath)
	if absErr != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", absErr)
		os.Exit(1)
	}
	// User-level integrations keep their installation state beside the user's
	// own hook state (~/.axivow), never in the root-owned shared directory:
	// install/uninstall run as the user, so the shared policy-cache directory
	// is not writable and capabilities read the per-user copy.
	// 先加载配置，再按配置路径决定用户 home。sudo 可能把进程 HOME 留在
	// root，不能用它覆盖安装脚本已经解析出的用户目录。
	var cfg *config.Config
	if loaded, err := config.Load(configPath); err == nil {
		cfg = &loaded
	} else if cmd == "install" {
		// 配置不可读时无法确认 opt-in；安装按未启用处理，绝不猜测并改写产品配置。
		fmt.Fprintf(os.Stderr, "Axivow: cannot read config %q; integrations are treated as disabled: %v\n", configPath, err)
	}
	home, stateDir := managedUserHome(configAbs, cfg, processHome)
	registry := integration.DefaultAdapters()
	if cfg != nil {
		applyCursorSettings(registry, *cfg)
		applyDeepSeekHarnessSettings(registry, *cfg)
		integration.ConfigureCodex(registry, cfg.Integrations.Codex.Scope)
	}
	selected, err := selectedAdapters(registry, agents, *all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	if *allUsers {
		if cmd != "install" {
			fmt.Fprintln(os.Stderr, "Axivow: --all-users 只用于 install")
			os.Exit(2)
		}
		if *settings != "" || *modsState != "" {
			fmt.Fprintln(os.Stderr, "Axivow: --all-users 不能与 --settings/--mods-state 单用户覆盖同时使用")
			os.Exit(2)
		}
		runAllUsersInstall(cfg, selected, exePath, *ifDue)
		return
	}
	if *ifDue {
		fmt.Fprintln(os.Stderr, "Axivow: --if-due 只能与 --all-users 一起使用")
		os.Exit(2)
	}
	failures := 0
	for _, agentAdapter := range selected {
		if cmd == "install" {
			if reason := skipInstallReason(cfg, agentAdapter); reason != "" {
				printInstallOutcome(agentAdapter.Descriptor().DisplayName, integration.InstallOutcome{
					Status: integration.InstallStatusSkipped,
					Reason: reason,
				})
				continue
			}
		}
		homes := manageHomesFor(agentAdapter, cfg, home, *settings != "")
		for _, targetHome := range homes {
			paths := adapterPathsFor(agentAdapter, cfg, targetHome, stateDir)
			if *settings != "" {
				paths.SettingsPath = *settings
			}
			if *modsState != "" && string(agentAdapter.Descriptor().ID) == productClaudeCode {
				// 只覆盖 Claude Code 的 Mods 状态文件；其他产品的状态路径必须
				// 保持 adapter 默认，否则会把 OpenClaw 等状态写进 mods-bridge.json。
				paths.ProductStatePath = *modsState
			}
			var ownershipFixes []error
			if cmd == "install" {
				ownershipFixes, err = installAdapterWithOwnership(
					agentAdapter,
					installOptionsFor(agentAdapter, cfg, targetHome, exePath, configAbs, paths),
					paths,
				)
			} else {
				options := integration.UninstallOptions{
					Home:             targetHome,
					ExePath:          exePath,
					AxivowConfigPath: configAbs,
					SettingsPath:     paths.SettingsPath,
					ProductStatePath: paths.ProductStatePath,
				}
				if cfg != nil {
					options.ProductProfile = cfg.Integrations.DeepSeekHarness.Profile
					options.ProductBinaryPath = cfg.Integrations.DeepSeekHarness.BinaryPath
					options.CodexScope = cfg.Integrations.Codex.Scope
				}
				err = agentAdapter.Uninstall(options)
			}
			if err != nil {
				failures += reportManageError(cmd, agentAdapter, targetHome, err)
				continue
			}
			// chown 失败不阻断其他产品，但必须如实计入安装报告。
			for _, fix := range ownershipFixes {
				failures++
				fmt.Fprintf(os.Stderr, "Axivow: %s installed, but restoring file ownership failed (%s): %v\n", agentAdapter.Descriptor().ID, targetHome, fix)
			}
			if cmd == "install" {
				if reporter, ok := agentAdapter.(integration.InstallOutcomeReporter); ok {
					printInstallOutcome(agentAdapter.Descriptor().DisplayName, reporter.LastInstallOutcome())
					continue
				}
				outcome := integration.InstallOutcome{Status: integration.InstallStatusInstalled}
				if paths.SettingsPath != "" {
					outcome.Paths = []string{paths.SettingsPath}
				}
				printInstallOutcome(agentAdapter.Descriptor().DisplayName, outcome)
				continue
			}
			if paths.SettingsPath != "" {
				fmt.Printf("  ok    %-20s uninstalled (%s)\n", installDisplayName(agentAdapter.Descriptor().DisplayName), paths.SettingsPath)
			} else {
				fmt.Printf("  ok    %-20s uninstalled\n", installDisplayName(agentAdapter.Descriptor().DisplayName))
			}
		}
	}
	if cmd == "install" {
		// 记录 Axivow 管理标记：purge 只在该标记存在时删除用户自己的 agent.yaml。
		ids := make([]string, 0, len(selected))
		for _, agentAdapter := range selected {
			ids = append(ids, string(agentAdapter.Descriptor().ID))
		}
		if err := app.WriteUserStateMarker(stateDir, ids); err != nil {
			fmt.Fprintln(os.Stderr, "Axivow: failed to write the user management marker:", err)
		}
	}
	if failures > 0 {
		os.Exit(1)
	}
}

// reportManageError classifies one per-product install/uninstall error and
// returns the failure increment. A missing product CLI/config during install
// (for example OpenClaw is not installed) is a skip, not a failure: install
// --all must not exit non-zero on a machine without that product.
func reportManageError(cmd string, agentAdapter integration.Adapter, targetHome string, err error) int {
	name := installDisplayName(agentAdapter.Descriptor().DisplayName)
	if cmd == "install" {
		switch {
		case integration.IsMissingProductError(err):
			printInstallOutcome(name, integration.InstallOutcome{Status: integration.InstallStatusSkipped, Reason: "not installed"})
			return 0
		case integration.IsUnsupportedProductError(err):
			printInstallOutcome(name, integration.InstallOutcome{Status: integration.InstallStatusSkipped, Reason: "unsupported version or configuration"})
			return 0
		}
	}
	if cmd == "install" {
		fmt.Fprintf(os.Stderr, "  fail  %-20s %v\n", name, err)
	} else {
		fmt.Fprintf(os.Stderr, "  fail  %-20s uninstall %s: %v\n", name, targetHome, err)
	}
	return 1
}
