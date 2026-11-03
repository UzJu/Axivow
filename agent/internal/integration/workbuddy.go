package integration

import (
	"context"
	"io"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
	workbuddydiscovery "github.com/UzJu/Axivow/agent/internal/discovery/workbuddy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// WorkBuddy adapts WorkBuddy asset discovery and its user-level settings.json
// hooks. Two data roots can coexist on one machine (~/.workbuddy and
// ~/.workbuddy-ai); the adapter installs hooks into each existing root and
// records the result in an Axivow-owned state file.
type WorkBuddy struct{}

func NewWorkBuddy() *WorkBuddy { return &WorkBuddy{} }

func (*WorkBuddy) Descriptor() adapter.Descriptor { return workbuddy.New().Descriptor() }

func (*WorkBuddy) InstanceID(home string) string { return workbuddy.InstanceID(home) }

func (*WorkBuddy) Capabilities(home string) []adapter.Capability {
	return workbuddy.Capabilities(home)
}

func (*WorkBuddy) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return workbuddydiscovery.Discover(ctx, workbuddydiscovery.Options{Home: home, Workspaces: workspaces})
}

// Paths reports the primary settings.json (the first existing data root, or the
// default location when WorkBuddy is not installed) and the Axivow-owned state
// file. Install itself writes every existing data root, not only this one.
func (*WorkBuddy) Paths(home, axivowStateDir string) InstallPaths {
	settingsPath := filepath.Join(home, ".workbuddy", "settings.json")
	if paths := workbuddy.ExistingSettingsPaths(home); len(paths) > 0 {
		settingsPath = paths[0]
	}
	return InstallPaths{
		SettingsPath:     settingsPath,
		ProductStatePath: filepath.Join(axivowStateDir, "workbuddy-integration.json"),
	}
}

// Install writes Axivow hooks into every existing WorkBuddy data root and then
// records the state file. The configured timeout is passed through unchanged;
// the adapter rejects values outside 1–120 seconds and never substitutes a
// default of its own.
func (*WorkBuddy) Install(opts InstallOptions) error {
	return workbuddy.Install(opts.Home, opts.ExePath, opts.AxivowConfigPath, opts.ProductStatePath, opts.HookTimeoutSeconds)
}

// Uninstall removes only Axivow-owned hooks, backups and the state file.
func (*WorkBuddy) Uninstall(opts UninstallOptions) error {
	return workbuddy.Uninstall(opts.Home, opts.ExePath, opts.AxivowConfigPath, opts.ProductStatePath)
}

func (*WorkBuddy) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return workbuddy.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
