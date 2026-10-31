package integration

import (
	"context"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	hermesdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/hermes"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// Hermes adapts Hermes Agent read-only discovery to the generic seam. It
// deliberately has no HookHandler yet: shell-hook runtime integration arrives
// with the hook tasks.
type Hermes struct{}

func NewHermes() *Hermes { return &Hermes{} }

func (*Hermes) Descriptor() adapter.Descriptor { return hermes.New().Descriptor() }

func (*Hermes) InstanceID(home string) string { return hermes.HermesInstanceID(home) }

func (*Hermes) Capabilities(home string) []adapter.Capability { return hermes.Capabilities(home) }

func (*Hermes) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return hermesdiscovery.Discover(ctx, hermesdiscovery.Options{Home: home, Workspaces: workspaces})
}

func (*Hermes) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		// Task 6 will install hooks into this file; Task 2 only reports it.
		SettingsPath:     hermes.ConfigPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "hermes-integration.json"),
	}
}

// Install only maintains Axivow's own state file; Hermes config.yaml is not
// modified and no hooks are registered in this phase.
func (*Hermes) Install(opts InstallOptions) error {
	if opts.ProductStatePath == "" {
		return nil
	}
	return hermes.WriteIntegrationState(opts.ProductStatePath, opts.Home)
}

func (*Hermes) Uninstall(opts UninstallOptions) error {
	if opts.ProductStatePath == "" {
		return nil
	}
	return hermes.RemoveIntegrationState(opts.ProductStatePath)
}
