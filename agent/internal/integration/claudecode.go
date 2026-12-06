package integration

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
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

// Install installs Settings Hooks first, then attempts the Mods plugin. A Mods
// failure or an unsupported client version never undoes or blocks the Hook
// installation: the outcome is recorded in mods-install.json beside the bridge
// state so capabilities and diagnostics report the real state.
func (*ClaudeCode) Install(opts InstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = claudecode.SettingsPath(opts.Home)
	}
	if err := claudecode.Install(settingsPath, opts.ExePath, opts.AxivowConfigPath); err != nil {
		return err
	}
	if opts.ProductStatePath == "" {
		return nil
	}

	statusPath := claudecode.ModsStatusPath(opts.ProductStatePath)
	install := claudecode.InstallationSurface(opts.Home)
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
	if err := claudecode.Uninstall(settingsPath, opts.ExePath, opts.AxivowConfigPath); err != nil {
		errs = append(errs, err)
	}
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
