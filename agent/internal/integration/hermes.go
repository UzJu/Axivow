package integration

import (
	"context"
	"errors"
	"io"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	hermesdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/hermes"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// FailClosedError 是 Hermes Hook 内部错误的可识别类型。main 只在
// integrations.hermes.fail_closed 为 true 且产品为 hermes 时把它映射为退出码
// 2（Hermes 对 pre_tool_call 的阻断语义）；其他情况仍返回退出码 1。
type FailClosedError = hermes.FailClosedError

// Hermes adapts Hermes Agent read-only discovery to the generic seam. Shell
// hooks are registered into Hermes config.yaml by the install task; runtime
// hook decisions are handled by HandleHook below.
type Hermes struct{}

func NewHermes() *Hermes { return &Hermes{} }

func (*Hermes) Descriptor() adapter.Descriptor { return hermes.New().Descriptor() }

func (*Hermes) InstanceID(home string) string { return hermes.HermesInstanceID(home) }

func (*Hermes) Capabilities(home string) []adapter.Capability { return hermes.Capabilities(home) }

// CapabilitiesWithSettings reports capabilities with the deployment's
// integrations.hermes settings. enabled=false means the Agent has not opted in:
// runtime and enforcement capabilities must not be claimed (R20).
func (*Hermes) CapabilitiesWithSettings(home string, settings HookSettings) []adapter.Capability {
	return hermes.CapabilitiesWithOptions(home, hermes.CapabilityOptions{HooksEnabled: settings.Enabled})
}

// HandleHook reads one Hermes shell hook event from stdin and writes the
// decision to stdout, recording scrubbed events to the local spool.
func (*Hermes) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return hermes.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}

// RecordHookGap records input the core never handed to HandleHook (stdin read
// failure or the 1 MiB input limit). It records only a fixed reason and the
// event name, never payload bytes.
func (*Hermes) RecordHookGap(spoolPath, instanceID, eventName, reason string) error {
	return hermes.RecordHookGap(spoolPath, instanceID, eventName, reason)
}

func (*Hermes) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return hermesdiscovery.Discover(ctx, hermesdiscovery.Options{Home: home, Workspaces: workspaces})
}

func (*Hermes) Paths(home, axivowStateDir string) InstallPaths {
	_ = axivowStateDir
	return InstallPaths{
		// Shell hooks are registered into the product's own config.yaml.
		SettingsPath: hermes.ConfigPath(home),
		// R19: the integration state is per user, not per daemon state dir.
		// Install, the helper and Capabilities(home) must agree on one path.
		ProductStatePath: hermes.DefaultStatePath(home),
	}
}

// Install registers Axivow-owned shell hooks into Hermes config.yaml only when
// integrations.hermes.enabled is true (explicit opt-in). A disabled deployment
// must not keep collecting: it removes only the Axivow-managed entries so that
// what the Agent reports as disabled matches what Hermes actually runs. The
// state file is rewritten afterwards, so integrity/runtime facts reflect the
// disabled state. User hooks, hooks.outbound and all other user content are
// preserved; uninstall is idempotent and never creates the config file.
func (*Hermes) Install(opts InstallOptions) error {
	if opts.Hooks.Enabled {
		configPath := opts.SettingsPath
		if configPath == "" {
			configPath = hermes.ConfigPath(opts.Home)
		}
		version, _ := hermes.LocalVersion(opts.Home)
		if err := hermes.InstallHooks(configPath, opts.ExePath, opts.AxivowConfigPath, hermes.HookOptions{
			TimeoutSeconds: opts.Hooks.TimeoutSeconds,
			FailClosed:     opts.Hooks.FailClosed,
			ProductVersion: version,
		}); err != nil {
			return err
		}
	} else if opts.SettingsPath != "" {
		if err := hermes.UninstallHooks(opts.SettingsPath); err != nil {
			return err
		}
	}
	if opts.ProductStatePath == "" {
		return nil
	}
	return hermes.WriteIntegrationState(opts.ProductStatePath, opts.Home)
}

// Uninstall always removes Axivow-owned entries, even when the integration is
// currently disabled, so a disabled deployment still cleans up after itself.
func (*Hermes) Uninstall(opts UninstallOptions) error {
	configPath := opts.SettingsPath
	if configPath == "" {
		configPath = hermes.ConfigPath(opts.Home)
	}
	var errs []error
	if err := hermes.UninstallHooks(configPath); err != nil {
		errs = append(errs, err)
	}
	if err := hermes.RemoveIntegrationState(opts.ProductStatePath); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
