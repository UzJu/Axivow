package integration

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	codexdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/codex"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Codex adapts Codex discovery and hooks installation. Hook installation is
// incremental: only handlers carrying `--managed-by axivow` are added or
// removed, user entries and description are preserved. Scope is either "user"
// ($CODEX_HOME/hooks.json, TUI trust) or "system" (/etc/codex/hooks.json,
// managed, no trust). The scopes are mutually exclusive because Codex runs both
// sources additively when both exist.
type Codex struct {
	// scope is integrations.codex.scope. It is configured before the adapter is
	// used (app.New / helper startup) and only read afterwards.
	scope string
	// hooksAllowed is the managed-policy check seam. Production uses
	// codex.HooksAllowed; tests override it so no test reads host
	// /etc/codex (or %ProgramData%) policy files.
	hooksAllowed func(home string) error
	// binaryAvailable is the CLI-presence seam used by NeedsInstall.
	// Production uses codex.BinaryAvailable; tests override it so the fast path
	// stays independent of any Codex installed on the host.
	binaryAvailable func(home string) bool
	// systemHooksManaged is the read-only seam for detecting an existing
	// /etc/codex/hooks.json Axivow install. When system hooks exist, the
	// per-user install must not add user-level hooks (Codex would run both).
	// Tests override it so they never read the host /etc/codex.
	systemHooksManaged func() (bool, error)
}

func NewCodex() *Codex { return &Codex{} }

// ConfigureScope sets the install scope. Empty is the user default.
func (c *Codex) ConfigureScope(scope string) {
	if IsSystemScope(scope) {
		c.scope = codex.ScopeSystem
		return
	}
	c.scope = codex.ScopeUser
}

// ConfigureCodex applies integrations.codex.scope to the registered adapter.
// The core calls it after loading config; a missing adapter is a no-op.
func ConfigureCodex(registry *Registry, scope string) {
	if registry == nil {
		return
	}
	agentAdapter, ok := registry.Get("codex")
	if !ok {
		return
	}
	if c, ok := agentAdapter.(*Codex); ok {
		c.ConfigureScope(scope)
	}
}

// IsSystemScope reports whether integrations.codex.scope selects system-managed
// hooks. Empty and "user" select the user-level install.
func IsSystemScope(scope string) bool {
	return strings.TrimSpace(scope) == codex.ScopeSystem
}

// CodexSystemHooksSupported reports whether this OS supports system-managed
// Codex hooks. Windows returns ErrProductUnsupported.
func CodexSystemHooksSupported() error { return codex.SystemHooksSupported() }

// EnsureCodexSystemHooks installs/repairs system-managed hooks when the
// configured scope is system. It returns nil immediately for user scope and
// ErrProductUnsupported on Windows. The daemon calls it once at startup; it
// never writes user-level hooks.
func EnsureCodexSystemHooks(scope, exePath string, normalTimeout, shortTimeout int) error {
	if !IsSystemScope(scope) {
		return nil
	}
	opts, err := codex.DefaultSystemHooksOptions(exePath)
	if err != nil {
		return err
	}
	opts.Timeouts = codex.HookTimeouts{Normal: normalTimeout, Short: shortTimeout}
	_, err = codex.InstallSystemHooks(opts)
	return err
}

func (c *Codex) allowHooks(home string) error {
	if c.hooksAllowed != nil {
		return c.hooksAllowed(home)
	}
	return codex.HooksAllowed(home)
}

func (c *Codex) cliAvailable(home string) bool {
	if c.binaryAvailable != nil {
		return c.binaryAvailable(home)
	}
	return codex.BinaryAvailable(home)
}

// systemHooksPresent reports whether the endpoint already has Axivow-managed
// system hooks. Such an install is authoritative over per-user scope: adding
// user-level hooks would make every event run twice.
func (c *Codex) systemHooksPresent() bool {
	if c.systemHooksManaged != nil {
		managed, err := c.systemHooksManaged()
		return err == nil && managed
	}
	return codex.SystemHooksInstalled()
}

func (*Codex) Descriptor() adapter.Descriptor { return codex.New().Descriptor() }

func (*Codex) InstanceID(home string) string { return codex.CodexInstanceID(home) }

func (c *Codex) Capabilities(home string) []adapter.Capability {
	return codex.CapabilitiesWithScope(home, c.scope)
}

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
// managed policy never leave a state file claiming hooks are installed. In
// system scope (or when system hooks already exist) it instead removes stale
// user-level Axivow entries and never writes user hooks.
func (c *Codex) Install(opts InstallOptions) error {
	hooksPath := opts.SettingsPath
	if hooksPath == "" {
		hooksPath = codex.HooksPath(opts.Home)
	}
	// System scope replaces the user-level install: Codex loads system and user
	// hooks additively, so leaving old user-level Axivow entries would run every
	// event twice. A system install present on disk is equally authoritative
	// even when this user's YAML defaults to scope=user (the installer writes
	// the machine scope in /etc/axivow/agent.yaml, not the per-user copy).
	if IsSystemScope(opts.CodexScope) || c.systemHooksPresent() {
		var errs []error
		if err := codex.UninstallHooks(hooksPath); err != nil {
			errs = append(errs, err)
		}
		if err := codex.RemoveIntegrationState(opts.ProductStatePath); err != nil {
			errs = append(errs, err)
		}
		// 系统托管 hooks 是当前生效的安装：保留并补建用户级运行状态文件，
		// 否则 hook:runtime 无法记录首个真实事件（root 安装器只写 /etc/codex
		// 与 /var/lib/axivow）。没有系统 hooks 时才清理旧用户级证据。
		if c.systemHooksPresent() {
			if err := ensureSystemRuntimeState(opts.Home); err != nil {
				errs = append(errs, err)
			}
		} else if err := codex.RemoveRuntimeState(opts.Home); err != nil {
			errs = append(errs, err)
		}
		return errors.Join(errs...)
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

// NeedsInstall implements InstallChecker. It is the helper's read-only fast
// path: when the Codex CLI still resolves and hooks.json already carries the
// expected managed-command fingerprint, a full Install (which spawns
// `codex --version` and rewrites state) is unnecessary. Any doubt returns true
// so the caller falls back to Install. It never writes hooks.json, so a
// matching file keeps Codex's trust hash valid.
func (c *Codex) NeedsInstall(opts InstallOptions) bool {
	hooksPath := opts.SettingsPath
	if hooksPath == "" {
		hooksPath = codex.HooksPath(opts.Home)
	}
	// 系统托管 hooks 由 root 服务安装，per-user helper 不写用户 hooks；但它
	// 仍需清理残留的用户级条目并维护 hook:runtime 的运行证据文件。
	if IsSystemScope(opts.CodexScope) || c.systemHooksPresent() {
		return c.systemScopeNeedsWork(hooksPath, opts.Home)
	}
	if !c.cliAvailable(opts.Home) {
		return true
	}
	timeouts := codex.HookTimeouts{
		Normal: opts.HookTimeoutSeconds,
		Short:  opts.HookTimeoutShortSeconds,
	}
	want := codex.ExpectedHooksHash(opts.ExePath, opts.AxivowConfigPath, timeouts)
	if status, err := codex.VerifyHooks(hooksPath, want); err != nil || status != "ok" {
		return true
	}
	if opts.ProductStatePath != "" {
		// The state file records install evidence and is paired with the hooks
		// install. A missing file means the integration is incomplete even when
		// hooks.json still matches.
		if _, err := os.Stat(opts.ProductStatePath); err != nil {
			return true
		}
	}
	return false
}

// systemScopeNeedsWork 报告系统托管场景下 helper 仍需做的工作：删除残留的
// 用户级 Axivow 条目，或补建/修正运行状态文件。系统 hooks 不存在且没有残留
// 时不触发 Install，避免助手循环反复启动 Codex 版本探测。
func (c *Codex) systemScopeNeedsWork(hooksPath, home string) bool {
	if managed, err := codex.SystemHooksManaged(hooksPath); err == nil && managed {
		return true
	}
	if !c.systemHooksPresent() {
		return false
	}
	state, err := codex.ReadRuntimeState(home)
	return err != nil || state.TrustRequired
}

// ensureSystemRuntimeState 保证 scope=system 下有可用的用户级运行状态文件。
// 已有文件只修正 trust_required（系统 hooks 为 managed，无需用户信任），不
// 清除 last_hook_event_at 等事件证据。
func ensureSystemRuntimeState(home string) error {
	state, err := codex.ReadRuntimeState(home)
	if err == nil {
		if !state.TrustRequired {
			return nil
		}
		state.TrustRequired = false
		return codex.WriteRuntimeState(home, state)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return codex.WriteRuntimeState(home, codex.RuntimeState{TrustRequired: false})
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
