package integration

import (
	"context"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	codexdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/codex"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// Codex adapts Codex read-only discovery to the generic seam. It deliberately
// has no HookHandler: this phase does not integrate Codex hooks at runtime.
type Codex struct{}

func NewCodex() *Codex { return &Codex{} }

func (*Codex) Descriptor() adapter.Descriptor { return codex.New().Descriptor() }

func (*Codex) InstanceID(home string) string { return codex.CodexInstanceID(home) }

func (*Codex) Capabilities(home string) []adapter.Capability { return codex.Capabilities(home) }

func (*Codex) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return codexdiscovery.Discover(ctx, codexdiscovery.Options{Home: home, Workspaces: workspaces})
}

func (*Codex) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		// Codex 自身的 config.toml 不会被修改，因此不报告配置路径。
		SettingsPath:     "",
		ProductStatePath: filepath.Join(axivowStateDir, "codex-integration.json"),
	}
}

// Install only maintains Axivow's own state file; Codex configuration is never
// modified and no hooks are registered.
func (*Codex) Install(opts InstallOptions) error {
	if opts.ProductStatePath == "" {
		return nil
	}
	return codex.WriteIntegrationState(opts.ProductStatePath, opts.Home)
}

func (*Codex) Uninstall(opts UninstallOptions) error {
	if opts.ProductStatePath == "" {
		return nil
	}
	return codex.RemoveIntegrationState(opts.ProductStatePath)
}
