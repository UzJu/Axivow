package integration

import (
	"context"
	"io"
	"path/filepath"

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

// HandleHook reads one Hermes shell hook event from stdin and writes the
// decision to stdout, recording scrubbed events to the local spool.
func (*Hermes) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error {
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
