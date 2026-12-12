package integration

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	ccdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/claudecode"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// ClaudeCode adapts the Claude Code implementation to the generic seam.
type ClaudeCode struct{}

func NewClaudeCode() *ClaudeCode { return &ClaudeCode{} }

func (*ClaudeCode) Descriptor() adapter.Descriptor { return claudecode.New().Descriptor() }

func (*ClaudeCode) InstanceID(home string) string { return claudecode.ClaudeInstanceID(home) }

func (*ClaudeCode) Capabilities(home string) []adapter.Capability {
	return claudecode.Capabilities(home)
}

func (*ClaudeCode) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return ccdiscovery.Discover(ctx, ccdiscovery.Options{Home: home, Workspaces: workspaces})
}

// ProjectRoots returns project directories recorded in ~/.claude.json so the
// Agent can report and scan them even when no project config folder exists.
func (*ClaudeCode) ProjectRoots(home string) []string {
	return ccdiscovery.ProjectRoots(home)
}

func (*ClaudeCode) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     claudecode.SettingsPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "mods-bridge.json"),
	}
}

// InstallPerUser marks Claude Code as a per-user integration: the machine
// service must enumerate every real user home instead of only the account that
// ran the installer.
func (*ClaudeCode) InstallPerUser() bool { return true }

// PrepareHome creates ~/.claude (and its skills directory) for a user before a
// root machine service writes settings. Directories that already exist are left
// untouched; only ones created here are handed to the home owner so the atomic
// settings write derives the right owner from its parent.
func (*ClaudeCode) PrepareHome(home string) error {
	if home == "" {
		return nil
	}
	dir := claudecode.ConfigDir(home)
	if err := prepareUserDir(dir, home); err != nil {
		return err
	}
	return prepareUserDir(filepath.Join(dir, "skills"), home)
}

func prepareUserDir(dir, home string) error {
	if _, err := os.Lstat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	chownToDirOwner(dir, home)
	return nil
}

// Present reports whether this user has Claude Code installed or has already
// used it. The all-users installer only creates ~/.claude for these users so
// employees who never use Claude Code do not get an Axivow-owned config tree.
// A machine-wide CLI (for example Homebrew's /opt/homebrew/bin/claude) counts
// for every home, because every user can run it; only per-home candidates are
// resolved from the home argument.
func (*ClaudeCode) Present(home string) bool {
	if home == "" {
		return false
	}
	if len(claudecode.InstalledSurfaces(home)) > 0 {
		return true
	}
	if _, err := os.Stat(claudecode.ConfigDir(home)); err == nil {
		return true
	}
	if _, err := os.Stat(claudecode.SettingsPath(home)); err == nil {
		return true
	}
	return false
}

// NeedsInstall is the read-only repair check used by the all-users pass. It
// verifies every registered Hook command and the Mods status file; any missing
// or stale entry falls back to a full, idempotent Install. A failed Mods
// install, an unreadable/corrupt status file, or a status recorded for a
// different client version must retry instead of being treated as installed.
func (*ClaudeCode) NeedsInstall(opts InstallOptions) bool {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = claudecode.SettingsPath(opts.Home)
	}
	install := claudecode.InstallationSurface(opts.Home)
	if claudecode.HooksNeedInstall(settingsPath, opts.ExePath, opts.AxivowConfigPath, install.Version) {
		return true
	}
	if opts.ProductStatePath == "" {
		return false
	}
	status, err := claudecode.LoadModsStatus(claudecode.ModsStatusPath(opts.ProductStatePath))
	if err != nil {
		// 状态文件缺失或损坏：无法确认 Mods 已正确安装，必须重试。
		return true
	}
	switch status.State {
	case claudecode.ModsStateFailed:
		return true
	case claudecode.ModsStateInstalled, claudecode.ModsStateUnsupported:
		return status.ProductVersion != install.Version
	default:
		return false
	}
}

// Install installs Settings Hooks first, then attempts the Mods plugin. A Mods
// failure or an unsupported client version never undoes or blocks the Hook
// installation: the outcome is recorded in mods-install.json beside the bridge
// state so capabilities and diagnostics report the real state.
func (*ClaudeCode) Install(opts InstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = claudecode.SettingsPath(opts.Home)
	}
	install := claudecode.InstallationSurface(opts.Home)
	if err := claudecode.Install(settingsPath, opts.ExePath, opts.AxivowConfigPath, install.Version); err != nil {
		return err
	}
	if opts.ProductStatePath == "" {
		return nil
	}

	statusPath := claudecode.ModsStatusPath(opts.ProductStatePath)
	version, versionReason, surface := install.Version, install.VersionReason, install.Surface
	support := claudecode.ModsSupport(version, surface)
	status := claudecode.ModsInstallStatus{
		Product:         "claude-code",
		AdapterVersion:  claudecode.AdapterVersion(),
		ProductVersion:  version,
		Surface:         surface,
		RequiredVersion: support.RequiredVersion,
	}
	if !support.Supported {
		status.State = claudecode.ModsStateUnsupported
		status.Reason = support.Reason
		if status.Reason == "" {
			status.Reason = versionReason
		}
		_ = claudecode.WriteModsStatus(statusPath, status)
		return nil
	}

	pluginDir, err := claudecode.InstallModsFromState(
		filepath.Dir(settingsPath),
		opts.ProductStatePath,
		claudecode.ModsTarget{Version: version, Surface: surface},
	)
	if err != nil {
		status.State = claudecode.ModsStateFailed
		status.Error = err.Error()
		if versionReason != "" {
			status.Reason = versionReason
		}
		_ = claudecode.WriteModsStatus(statusPath, status)
		// Hooks 已安装；Mods 失败只降级，不中断集成安装。
		return nil
	}
	status.State = claudecode.ModsStateInstalled
	status.PluginDir = pluginDir
	if _, statErr := os.Stat(opts.ProductStatePath); errors.Is(statErr, os.ErrNotExist) {
		// 首次安装时 Agent 服务可能尚未写入 bridge state；插件会在
		// session.start 读取。此阶段不得报告事件已接入。
		status.Reason = "插件已安装；bridge state 尚未生成，Agent 启动后插件在 session.start 读取"
	}
	_ = claudecode.WriteModsStatus(statusPath, status)
	return nil
}

// Uninstall removes Hooks, the Axivow-owned Mods plugin, and the Mods install
// status. It never touches other plugins or user skills.
func (*ClaudeCode) Uninstall(opts UninstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = claudecode.SettingsPath(opts.Home)
	}
	var errs []error
	// settings.json 不存在时没有可撤销的 Hook；不要为此创建 ~/.claude
	// （机器服务会以 root 属主建出目录，用户从未安装过该产品）。
	if _, statErr := os.Stat(settingsPath); statErr == nil {
		if err := claudecode.Uninstall(settingsPath, opts.ExePath, opts.AxivowConfigPath); err != nil {
			errs = append(errs, err)
		}
	} else if !os.IsNotExist(statErr) {
		errs = append(errs, statErr)
	}
	installfile.RemoveOwnedBackups(settingsPath)
	if err := claudecode.UninstallMods(filepath.Dir(settingsPath)); err != nil {
		errs = append(errs, err)
	}
	if opts.ProductStatePath != "" {
		_ = os.Remove(claudecode.ModsStatusPath(opts.ProductStatePath))
	}
	return errors.Join(errs...)
}

func (*ClaudeCode) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return claudecode.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
