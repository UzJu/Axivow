package integration

import (
	"context"
	"errors"
	"io"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	codexdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/codex"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Codex adapts Codex discovery and the user-level hooks.json integration. Hook
// installation is incremental: only handlers carrying `--managed-by axivow` are
// added or removed, user entries and description are preserved.
type Codex struct {
	// hooksAllowed is the managed-policy check seam. Production uses
	// codex.HooksAllowed; tests override it so no test reads host
	// /etc/codex (or %ProgramData%) policy files.
	hooksAllowed func(home string) error
}

func NewCodex() *Codex { return &Codex{} }

func (c *Codex) allowHooks(home string) error {
	if c.hooksAllowed != nil {
		return c.hooksAllowed(home)
	}
	return codex.HooksAllowed(home)
}

func (*Codex) Descriptor() adapter.Descriptor { return codex.New().Descriptor() }

func (*Codex) InstanceID(home string) string { return codex.CodexInstanceID(home) }

func (*Codex) Capabilities(home string) []adapter.Capability { return codex.Capabilities(home) }

func (*Codex) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return codexdiscovery.Discover(ctx, codexdiscovery.Options{Home: home, Workspaces: workspaces})
}

func (*Codex) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     codex.HooksPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "codex-integration.json"),
	}
}

// Install checks the Codex version, the user's own configuration and managed
// policy first, then installs hooks.json entries, and only records the Axivow
// state after both succeeded. Unsupported versions, denied or unparseable
// managed policy never leave a state file claiming hooks are installed.
func (c *Codex) Install(opts InstallOptions) error {
	hooksPath := opts.SettingsPath
	if hooksPath == "" {
		hooksPath = codex.HooksPath(opts.Home)
	}
	version, reason := codex.DetectVersion(opts.Home)
	if err := codex.CheckHookVersion(version, reason); err != nil {
		return err
	}
	if err := c.allowHooks(opts.Home); err != nil {
		return err
	}
	timeouts := codex.HookTimeouts{
		Normal: opts.HookTimeoutSeconds,
		Short:  opts.HookTimeoutShortSeconds,
	}
	if err := codex.InstallHooks(hooksPath, opts.ExePath, opts.AxivowConfigPath, timeouts); err != nil {
		return err
	}
	if opts.ProductStatePath == "" {
		return nil
	}
	hash := codex.ExpectedHooksHash(opts.ExePath, opts.AxivowConfigPath, timeouts)
	return codex.WriteIntegrationState(opts.ProductStatePath, codex.NewIntegrationState(opts.Home, hash))
}

// Uninstall removes Axivow-owned hooks and both state files. It never deletes
// hooks.json, config.toml or unrelated user entries.
func (*Codex) Uninstall(opts UninstallOptions) error {
	hooksPath := opts.SettingsPath
	if hooksPath == "" {
		hooksPath = codex.HooksPath(opts.Home)
	}
	var errs []error
	if err := codex.UninstallHooks(hooksPath); err != nil {
		errs = append(errs, err)
	}
	if err := codex.RemoveIntegrationState(opts.ProductStatePath); err != nil {
		errs = append(errs, err)
	}
	if err := codex.RemoveRuntimeState(opts.Home); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (*Codex) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return codex.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
