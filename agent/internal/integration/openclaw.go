package integration

import (
	"context"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
	discoveryopenclaw "github.com/UzJu/Axivow/agent/internal/discovery/openclaw"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// OpenClaw adapts OpenClaw discovery and its in-process bridge plugin to the
// generic seam. It deliberately has no HookHandler until the bridge protocol is
// implemented; the plugin calls the Agent helper or the hook subcommand.
type OpenClaw struct{}

func NewOpenClaw() *OpenClaw { return &OpenClaw{} }

func (*OpenClaw) Descriptor() adapter.Descriptor { return openclaw.New().Descriptor() }

func (*OpenClaw) InstanceID(home string) string { return openclaw.InstanceID(home) }

func (*OpenClaw) Capabilities(home string) []adapter.Capability { return openclaw.Capabilities(home) }

// Discover scans OpenClaw configuration and install evidence. Credentials are
// never collected; configuration is read through OpenClaw's own CLI.
func (*OpenClaw) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return discoveryopenclaw.Discover(ctx, discoveryopenclaw.Options{Home: home, Workspaces: workspaces})
}

func (*OpenClaw) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     openclaw.ConfigPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "openclaw-integration.json"),
	}
}

// Install writes the Axivow bridge plugin and patches only Axivow-owned
// OpenClaw configuration entries.
func (*OpenClaw) Install(opts InstallOptions) error {
	return openclaw.Install(context.Background(), openclaw.InstallConfig{
		Home:               opts.Home,
		ExePath:            opts.ExePath,
		AxivowConfigPath:   opts.AxivowConfigPath,
		SettingsPath:       opts.SettingsPath,
		ProductStatePath:   opts.ProductStatePath,
		HookTimeoutSeconds: opts.HookTimeoutSeconds,
		MaxObserveInflight: opts.MaxObserveInflight,
		HelperStatePath:    opts.HelperStatePath,
	})
}

func (*OpenClaw) Uninstall(opts UninstallOptions) error {
	return openclaw.Uninstall(context.Background(), openclaw.InstallConfig{
		Home:             opts.Home,
		ExePath:          opts.ExePath,
		AxivowConfigPath: opts.AxivowConfigPath,
		SettingsPath:     opts.SettingsPath,
		ProductStatePath: opts.ProductStatePath,
	})
}
