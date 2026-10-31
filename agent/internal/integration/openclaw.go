package integration

import (
	"context"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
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

// Discover returns an empty, complete snapshot until the OpenClaw discovery
// package lands. An empty complete snapshot is safe: it never tombstones
// another product's assets and does not claim OpenClaw assets were scanned.
func (*OpenClaw) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	now := time.Now().UTC()
	return inventory.Snapshot{
		ScanID:       "openclaw-" + now.Format("20060102T150405"),
		SourceScope:  "openclaw",
		AgentProduct: "openclaw",
		Complete:     false,
		ObservedAt:   now,
	}
}

func (*OpenClaw) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     openclaw.ConfigPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "openclaw-integration.json"),
	}
}

// Install currently records the Axivow-owned integration marker only. Plugin
// installation and configuration patching are added by the bridge task.
func (*OpenClaw) Install(opts InstallOptions) error {
	return openclaw.WriteIntegrationState(opts.ProductStatePath, opts.Home)
}

func (*OpenClaw) Uninstall(opts UninstallOptions) error {
	return openclaw.RemoveIntegrationState(opts.ProductStatePath)
}
