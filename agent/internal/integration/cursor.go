package integration

import (
	"context"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/cursor"
	cursordiscovery "github.com/UzJu/Axivow/agent/internal/discovery/cursor"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// Cursor adapts Cursor read-only discovery to the generic seam. Install only
// maintains Axivow's own state file; this phase writes no hooks.json and does
// not implement a HookHandler.
type Cursor struct{}

func NewCursor() *Cursor { return &Cursor{} }

func (*Cursor) Descriptor() adapter.Descriptor { return cursor.New().Descriptor() }

func (*Cursor) InstanceID(home string) string { return cursor.CursorInstanceID(home) }

func (*Cursor) Capabilities(home string) []adapter.Capability { return cursor.Capabilities(home) }

func (*Cursor) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return cursordiscovery.Discover(ctx, cursordiscovery.Options{Home: home, Workspaces: workspaces})
}

// Paths reports the user-level hooks.json path that a later task will manage
// (when scope includes "user") and the Axivow-owned integration marker.
func (*Cursor) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     cursor.HooksPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "cursor-integration.json"),
	}
}

// Install records the integration marker only. Writing Cursor's hooks.json is
// deferred to the hook-install task.
func (*Cursor) Install(opts InstallOptions) error {
	if opts.ProductStatePath == "" {
		return nil
	}
	version, _ := cursor.DetectVersion(opts.Home)
	return cursor.WriteIntegrationState(opts.ProductStatePath, cursor.NewIntegrationState(version))
}

func (*Cursor) Uninstall(opts UninstallOptions) error {
	return cursor.RemoveIntegrationState(opts.ProductStatePath)
}
