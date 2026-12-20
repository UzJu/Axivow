package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

// installAdapterWithOwnership runs one per-home install and restores ownership
// of the Axivow-managed files afterwards. Ownership failures are returned
// separately: they must be reported, but must not turn a successful install
// into a product failure or stop other products.
func installAdapterWithOwnership(agentAdapter integration.Adapter, opts integration.InstallOptions, paths integration.InstallPaths) ([]error, error) {
	ownership := integration.NewInstallOwnership(opts.Home)
	managed := integration.ManagedInstallPaths(agentAdapter, opts, paths)
	ownership.Capture(managed...)
	// Axivow-exclusive trees (Claude Mods plugin dir) are chowned recursively;
	// shared product directories are never walked.
	for _, root := range integration.RecursiveOwnershipPaths(agentAdapter, opts) {
		ownership.CaptureTree(root)
	}
	if err := agentAdapter.Install(opts); err != nil {
		return nil, err
	}
	// The adapter may have created additional files (for example Cline hook
	// scripts or an install outcome); refresh the managed list before restoring.
	managed = integration.ManagedInstallPaths(agentAdapter, opts, paths)
	return ownership.Restore(managed...), nil
}

// agentList accepts repeated --agent flags and comma-separated values.
type agentList []string

func (a *agentList) String() string { return strings.Join(*a, ",") }

func (a *agentList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*a = append(*a, part)
		}
	}
	return nil
}

// selectedAdapters resolves --agent/--all. No selector means every known
// product, matching install/uninstall/purge defaults.
func selectedAdapters(registry *integration.Registry, agents agentList, all bool) ([]integration.Adapter, error) {
	if all || len(agents) == 0 {
		out := make([]integration.Adapter, 0, len(registry.List()))
		for _, id := range registry.List() {
			if agentAdapter, ok := registry.Get(id); ok {
				out = append(out, agentAdapter)
			}
		}
		return out, nil
	}
	seen := map[adapter.ProductID]bool{}
	var out []integration.Adapter
	for _, name := range agents {
		id := adapter.ProductID(name)
		if seen[id] {
			continue
		}
		agentAdapter, ok := registry.Get(id)
		if !ok {
			return nil, fmt.Errorf("未知产品 %q（已知：%v）", name, registry.List())
		}
		seen[id] = true
		out = append(out, agentAdapter)
	}
	return out, nil
}

// shouldInstall reports whether an install pass should touch this adapter.
// integrations.<product>.enabled=false skips that product's installation only;
// uninstall always runs so disabling an integration never leaves Axivow entries
// behind. When the configuration could not be loaded (cfg == nil) the enabled
// flag cannot be confirmed, so products with an install switch are skipped.
func shouldInstall(install bool, cfg *config.Config, agentAdapter integration.Adapter) bool {
	if !install {
		return true
	}
	if cfg == nil {
		switch agentAdapter.Descriptor().ID {
		case adapter.ProductID("codex"),
			adapter.ProductID("kilocode"),
			adapter.ProductID("workbuddy"),
			adapter.ProductID("qoder"),
			adapter.ProductID("qoder-cn"),
			adapter.ProductID("hermes"),
			adapter.ProductID("antigravity"),
			adapter.ProductID("deepseek-harness"):
			return false
		default:
			return true
		}
	}
	switch agentAdapter.Descriptor().ID {
	case adapter.ProductID("codex"):
		return cfg.Integrations.Codex.IsEnabled()
	case adapter.ProductID("kilocode"):
		return cfg.Integrations.Kilocode.IsEnabled()
	case adapter.ProductID("workbuddy"):
		return cfg.Integrations.WorkBuddy.IsEnabled()
	case adapter.ProductID("qoder"):
		return cfg.Integrations.Qoder.IsEnabled()
	case adapter.ProductID("qoder-cn"):
		return cfg.Integrations.QoderCN.IsEnabled()
	case adapter.ProductID("hermes"):
		// Hermes shell hooks 是显式 opt-in：enabled 默认 false。
		return cfg.Integrations.Hermes.IsEnabled()
	case adapter.ProductID("antigravity"):
		return cfg.Integrations.Antigravity.Enabled
	case adapter.ProductID("cline"):
		return cfg.Integrations.Cline.IsEnabled()
	case adapter.ProductID("deepseek-harness"):
		// DeepSeek Harness bundle 安装是显式 opt-in：enabled 默认 false。
		return cfg.Integrations.DeepSeekHarness.IsEnabled()
	default:
		return true
	}
}

// qoderConfigDir returns the YAML config_dir override for a Qoder variant.
func qoderConfigDir(cfg *config.Config, id adapter.ProductID) string {
	if cfg == nil {
		return ""
	}
	switch id {
	case adapter.ProductID("qoder"):
		return cfg.Integrations.Qoder.ConfigDir
	case adapter.ProductID("qoder-cn"):
		return cfg.Integrations.QoderCN.ConfigDir
	default:
		return ""
	}
}

// isQoderAdapter reports whether the adapter is one of the Qoder variants,
// which are installed separately for every real user home.
func isQoderAdapter(a integration.Adapter) bool {
	id := a.Descriptor().ID
	return id == adapter.ProductID("qoder") || id == adapter.ProductID("qoder-cn")
}

// adapterPathsFor resolves product paths, applying the Qoder config_dir
// override when configured.
func adapterPathsFor(a integration.Adapter, cfg *config.Config, home, stateDir string) integration.InstallPaths {
	paths := a.Paths(home, stateDir)
	if override := qoderConfigDir(cfg, a.Descriptor().ID); override != "" {
		paths.SettingsPath = qoderadapter.SettingsPath(override)
		paths.ProductStatePath = qoderadapter.StatePath(override)
	}
	return paths
}

// manageHomesFor returns the homes an install/uninstall pass should touch.
// Qoder variants are per-user integrations: a machine service installs them
// for every real user home enumerated by discovery.user_homes_glob. An
// explicit settings override targets only the current home.
func manageHomesFor(a integration.Adapter, cfg *config.Config, home string, explicitSettings bool) []string {
	if !isQoderAdapter(a) || explicitSettings || cfg == nil {
		return []string{home}
	}
	homes := app.DiscoveryHomes(cfg)
	if len(homes) == 0 {
		return []string{home}
	}
	return homes
}

// skipInstallReason reports why an install pass must skip this adapter, or ""
// when it may proceed. When the configuration could not be loaded (cfg == nil)
// the enabled flag cannot be confirmed, so products with an install switch are
// skipped; WorkBuddy additionally requires the validated 1–120 hook timeout,
// so a failed config load must not write timeout 0.
func skipInstallReason(cfg *config.Config, agentAdapter integration.Adapter) string {
	if cfg == nil {
		switch agentAdapter.Descriptor().ID {
		case adapter.ProductID("workbuddy"):
			return "configuration not loaded; cannot validate integrations.workbuddy.hook_timeout_seconds (1-120)"
		case adapter.ProductID("codex"),
			adapter.ProductID("kilocode"),
			adapter.ProductID("qoder"),
			adapter.ProductID("qoder-cn"),
			adapter.ProductID("hermes"),
			adapter.ProductID("antigravity"),
			adapter.ProductID("deepseek-harness"):
			return fmt.Sprintf("configuration not loaded; cannot confirm integrations.%s.enabled", integrationConfigKey(agentAdapter.Descriptor().ID))
		default:
			return ""
		}
	}
	if !shouldInstall(true, cfg, agentAdapter) {
		return fmt.Sprintf("disabled in configuration (integrations.%s.enabled=false)", integrationConfigKey(agentAdapter.Descriptor().ID))
	}
	return ""
}

// integrationConfigKey maps a product ID to its YAML key where they differ.
func integrationConfigKey(id adapter.ProductID) string {
	switch id {
	case adapter.ProductID("qoder-cn"):
		return "qoder_cn"
	case adapter.ProductID("deepseek-harness"):
		return "deepseek_harness"
	default:
		return string(id)
	}
}

// hookTimeouts returns the per-product handler timeouts. Each product reads its
// own configuration block. WorkBuddy needs a validated 1–120 value, so callers
// must skip its install when cfg is nil (see skipInstallReason).
func hookTimeouts(cfg *config.Config, id adapter.ProductID) (normal, short int) {
	if cfg == nil {
		return 0, 0
	}
	switch id {
	case adapter.ProductID("codex"):
		return cfg.Integrations.Codex.HookTimeoutSeconds, cfg.Integrations.Codex.HookTimeoutShortSeconds
	case adapter.ProductID("workbuddy"):
		return cfg.Integrations.WorkBuddy.HookTimeoutSeconds, 0
	default:
		return 0, 0
	}
}

// installOptionsFor assembles per-adapter install inputs. Product-specific
// budgets stay in the adapter's own config block; other adapters ignore them.
func installOptionsFor(agentAdapter integration.Adapter, cfg *config.Config, home, exe, configPath string, paths integration.InstallPaths) integration.InstallOptions {
	opts := integration.InstallOptions{
		Home:             home,
		ExePath:          exe,
		AxivowConfigPath: configPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}
	if cfg != nil {
		// 需要 shell hooks 的产品（Hermes）只从 YAML 读取安装设置；其余产品
		// 忽略该字段。
		opts.Hooks = integration.HookSettings{
			Enabled:        cfg.Integrations.Hermes.Enabled,
			TimeoutSeconds: cfg.Integrations.Hermes.HookTimeoutSeconds,
			FailClosed:     cfg.Integrations.Hermes.FailClosed,
		}
	}
	switch agentAdapter.Descriptor().ID {
	case adapter.ProductID("antigravity"):
		opts.Hooks = integration.HookSettings{}
		if cfg != nil {
			opts.Hooks.Enabled = cfg.Integrations.Antigravity.Enabled
		}
	case adapter.ProductID("codex"):
		opts.HookTimeoutSeconds, opts.HookTimeoutShortSeconds = hookTimeouts(cfg, adapter.ProductID("codex"))
		if cfg != nil {
			opts.CodexScope = cfg.Integrations.Codex.Scope
		}
	case adapter.ProductID("openclaw"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.OpenClaw.HookTimeoutSeconds
			opts.MaxObserveInflight = cfg.Integrations.OpenClaw.MaxObserveInflight
			opts.HelperStatePath = helper.StatePath(cfg.EventSpoolPath())
		}
	case adapter.ProductID("kilocode"):
		if cfg != nil {
			// helper.json 与事件 spool 同目录；它不等同于策略缓存目录。
			opts.HelperStatePath = helper.StatePath(cfg.EventSpoolPath())
		}
	case adapter.ProductID("qoder"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.Qoder.HookTimeoutSeconds
		}
	case adapter.ProductID("qoder-cn"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.QoderCN.HookTimeoutSeconds
		}
	case adapter.ProductID("workbuddy"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.WorkBuddy.HookTimeoutSeconds
		}
	case adapter.ProductID("cursor"):
		if cfg != nil {
			opts.Workspaces = cfg.CursorProjectRoots()
		}
	case adapter.ProductID("cline"):
		if cfg != nil {
			opts.InstallScope = cfg.Integrations.Cline.InstallScope
			opts.WorkspaceRoots = cfg.Integrations.Cline.WorkspaceRoots
			opts.ManageHooksEnabled = cfg.Integrations.Cline.ManageHooksEnabled
		}
	case adapter.ProductID("deepseek-harness"):
		if cfg != nil {
			opts.ProductProfile = cfg.Integrations.DeepSeekHarness.Profile
			opts.ProductBinaryPath = cfg.Integrations.DeepSeekHarness.BinaryPath
			opts.HookTimeoutSeconds = cfg.Integrations.DeepSeekHarness.HookTimeoutSeconds
			opts.MaxObserveInflight = cfg.Integrations.DeepSeekHarness.MaxObserveInflight
			opts.PluginFailClosed = cfg.Integrations.DeepSeekHarness.FailClosed
			opts.HelperStatePath = helper.StatePath(cfg.EventSpoolPath())
		}
	}
	return opts
}

// managedUserHome 决定产品集成写入哪个用户。安装脚本用 dscl/getent 得到真实
// home 并把 --config 指到该用户的 ~/.axivow/agent.yaml；sudo 有时不会改掉进程
// HOME，继续用 os.UserHomeDir 会把 Hook 写到 root。配置或路径位于 .axivow
// 下时以它为准，机器级配置才回退进程 home。自定义 spool 仍决定状态目录。
func managedUserHome(configPath string, cfg *config.Config, processHome string) (home, stateDir string) {
	if processHome == "" {
		processHome = string(filepath.Separator)
	}
	home = processHome
	stateDir = filepath.Join(home, ".axivow")
	if user, dir, ok := homeFromAxivowDir(filepath.Dir(configPath)); ok {
		home, stateDir = user, dir
	}
	if cfg == nil {
		return home, stateDir
	}
	spool := strings.TrimSpace(cfg.EventSpoolPath())
	if spool == "" {
		return home, stateDir
	}
	dir := filepath.Dir(spool)
	stateDir = dir
	if user, _, ok := homeFromAxivowDir(dir); ok {
		home = user
	}
	return home, stateDir
}

func homeFromAxivowDir(dir string) (home, stateDir string, ok bool) {
	if filepath.Base(dir) != ".axivow" {
		return "", "", false
	}
	parent := filepath.Dir(dir)
	if parent == "" || parent == dir || parent == "." {
		return "", "", false
	}
	return parent, dir, true
}
