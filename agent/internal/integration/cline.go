package integration

import (
	"context"
	"io"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/cline"
	clinediscovery "github.com/UzJu/Axivow/agent/internal/discovery/cline"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Cline adapts Cline discovery and file-based hook script installation. Hook
// scripts are registered per event as <HookName> (Unix) or <HookName>.ps1
// (Windows); Axivow only manages files carrying the line-2 ownership marker and
// records their hashes in cline-integration.json.
type Cline struct{}

func NewCline() *Cline { return &Cline{} }

func (*Cline) Descriptor() adapter.Descriptor { return cline.New().Descriptor() }

func (*Cline) InstanceID(home string) string { return cline.InstanceID(home) }

func (*Cline) Capabilities(home string) []adapter.Capability { return cline.Capabilities(home) }

func (*Cline) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return clinediscovery.Discover(ctx, home, workspaces)
}

// Paths resolves the global Cline Hooks directory and the Axivow-owned manifest.
// An unresolvable Documents directory leaves SettingsPath empty; Install then
// returns the explicit resolution error instead of guessing a path.
func (*Cline) Paths(home, axivowStateDir string) InstallPaths {
	paths := InstallPaths{
		ProductStatePath: cline.ManifestPath(axivowStateDir),
	}
	if dir, err := cline.HooksDir(home); err == nil {
		paths.SettingsPath = dir
	}
	return paths
}

// Install registers the six wired Cline events. It returns an explicit error
// when the global Documents directory cannot be resolved or a same-name file is
// not Axivow-owned; it never overwrites user hooks.
func (*Cline) Install(opts InstallOptions) error {
	return cline.InstallHooks(
		opts.Home,
		clineStateDir(opts.Home, opts.ProductStatePath),
		opts.ExePath,
		opts.AxivowConfigPath,
		cline.ManagedHookEvents(),
		opts.InstallScope,
		opts.WorkspaceRoots,
		cline.InstallOptions{
			ManageHooksEnabled: opts.ManageHooksEnabled,
		},
	)
}

// Uninstall removes only Axivow-owned scripts whose hash still matches the
// manifest and restores hooksEnabled only when Axivow changed it.
func (*Cline) Uninstall(opts UninstallOptions) error {
	return cline.UninstallHooks(opts.Home, clineStateDir(opts.Home, opts.ProductStatePath))
}

// HandleHook forwards one Cline file-based hook invocation to the adapter. This
// forwarding is what makes integration.Cline satisfy HookHandler; without it the
// hook command and local helper report "未提供同步 Hook 处理".
func (*Cline) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return cline.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}

// clineStateDir derives the manifest directory from ProductStatePath, falling
// back to the default Axivow state directory for this home.
func clineStateDir(home, productStatePath string) string {
	if productStatePath != "" {
		return filepath.Dir(productStatePath)
	}
	return filepath.Join(home, ".axivow")
}
