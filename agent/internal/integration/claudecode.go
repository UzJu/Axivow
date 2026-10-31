package integration

import (
	"context"
	"io"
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

func (*ClaudeCode) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     claudecode.SettingsPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "mods-bridge.json"),
	}
}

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
	_, err := claudecode.InstallModsFromState(filepath.Dir(settingsPath), opts.ProductStatePath)
	return err
}

func (*ClaudeCode) Uninstall(opts UninstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = claudecode.SettingsPath(opts.Home)
	}
	if err := claudecode.Uninstall(settingsPath, opts.ExePath, opts.AxivowConfigPath); err != nil {
		return err
	}
	return claudecode.UninstallMods(filepath.Dir(settingsPath))
}

func (*ClaudeCode) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error {
	return claudecode.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
