package integration

import (
	"context"
	"io"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
	discoveryopenclaw "github.com/UzJu/Axivow/agent/internal/discovery/openclaw"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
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

// NeedsInstall implements InstallChecker. It performs the read-only steady
// check (managed plugin files, bridge parameters and gateway version, state,
// CLI binary identity and config shape) so the helper's ensure loop can skip a
// full Install (plugin copy and config patch) when everything already matches.
func (*OpenClaw) NeedsInstall(opts InstallOptions) bool {
	return openclaw.NeedsInstall(openclaw.InstallConfig{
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

// HandleHook implements integration.HookHandler for the bridge envelope. The
// bridge plugin calls the helper or this subcommand with one envelope.
func (*OpenClaw) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return openclaw.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
