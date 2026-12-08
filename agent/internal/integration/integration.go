// Package integration defines the product-agnostic seam between the Agent core
// and a concrete AI Agent product. Claude Code, Codex, Cursor, Kilo Code,
// OpenClaw, Qoder and WorkBuddy are the built-in implementations; the core never
// imports a product package directly.
package integration

import (
	"context"
	"fmt"
	"io"
	"sort"
	"sync"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// InstallPaths are the product-specific files an install/uninstall touches.
// SettingsPath is the product's own configuration file (for Claude Code
// settings.json); ProductStatePath is an Axivow-owned state file the adapter
// may create (Mods bridge state for Claude Code, integration marker for Codex).
// Both are resolved by Adapter.Paths so callers never hard-code a product path.
type InstallPaths struct {
	SettingsPath     string
	ProductStatePath string
}

// HookSettings carries the product-neutral shell-hook install inputs from the
// Agent YAML config. Products without shell hooks ignore them; each adapter
// stays the owner of what it registers.
type HookSettings struct {
	// Enabled is false by default: a product's own configuration is only
	// rewritten when the deployment explicitly opts in.
	Enabled bool
	// TimeoutSeconds is the per-entry hook timeout; adapters apply their own
	// validated default when it is zero.
	TimeoutSeconds int
	// FailClosed is honoured only by products with a verified synchronous
	// control point; the hook process reads it from AxivowConfigPath.
	FailClosed bool
}

// InstallOptions carries per-user install inputs. Adapters must only touch
// Axivow-owned entries: they never rewrite unrelated user configuration.
type InstallOptions struct {
	// Home is the user home whose product installation is being integrated.
	Home string
	// ExePath is the current axivow-agent executable.
	ExePath string
	// AxivowConfigPath is the YAML config path used by hook commands.
	AxivowConfigPath string
	// SettingsPath is the product configuration file to modify, if any.
	SettingsPath string
	// ProductStatePath is an Axivow-owned state file for this product.
	ProductStatePath string
	// Workspaces are configured project roots injected by the core from
	// discovery.workspace_roots (or a product-specific override). Products
	// without project-level integration ignore it.
	Workspaces []string
	// HookTimeoutSeconds bounds product hook handlers, where the product
	// supports per-handler timeouts (Codex, WorkBuddy). Zero selects the
	// adapter default only for products that define one (Codex); WorkBuddy
	// requires the validated 1–120 value from configuration. Adapters without
	// per-handler timeouts ignore it.
	HookTimeoutSeconds int
	// HookTimeoutShortSeconds bounds short-lived handlers (for example Codex
	// SessionEnd/Interrupt). Zero selects the adapter default.
	HookTimeoutShortSeconds int
	// MaxObserveInflight bounds concurrent observe-event subprocesses for
	// in-process bridges (OpenClaw). Other adapters ignore it.
	MaxObserveInflight int
	// HelperStatePath is the per-user helper state file the bridge plugin uses
	// for local IPC (OpenClaw, DeepSeek Harness). Other adapters ignore it.
	HelperStatePath string
	// ProductProfile selects a product sub-instance where the product supports
	// one (DeepSeek Harness profile). Other adapters ignore it.
	ProductProfile string
	// ProductBinaryPath is an explicit product CLI override (DeepSeek Harness
	// dsh binary). Absolute when set; other adapters ignore it.
	ProductBinaryPath string
	// PluginFailClosed makes an in-process plugin deny at its verified
	// synchronous control points when neither the helper nor the CLI can answer
	// (DeepSeek Harness). It is not a shell-hook setting.
	PluginFailClosed bool
	// Hooks carries shell-hook install settings (for example Hermes
	// integrations.hermes); ignored by products without shell hooks.
	Hooks HookSettings
	// InstallScope selects a product install location where the product supports
	// more than one (Cline: global or workspace). Empty selects the adapter
	// default.
	InstallScope string
	// CodexScope selects Codex hook installation scope ("user" or "system").
	// It is separate from InstallScope because Cline's global/workspace scope
	// has different semantics. Empty means the adapter default (user).
	CodexScope string
	// WorkspaceRoots are absolute project roots for workspace-scoped installs.
	WorkspaceRoots []string
	// ManageHooksEnabled lets an adapter enable the product's own hook switch
	// when the user disabled it. Adapters record and restore the original value.
	ManageHooksEnabled bool
}

// UninstallOptions mirrors InstallOptions for removal.
type UninstallOptions struct {
	Home             string
	ExePath          string
	AxivowConfigPath string
	SettingsPath     string
	ProductStatePath string
	// Workspaces is a fallback for products whose install state is missing.
	Workspaces []string
	// ProductProfile and ProductBinaryPath mirror InstallOptions for products
	// that need them to locate their own install (DeepSeek Harness).
	ProductProfile    string
	ProductBinaryPath string
	// CodexScope mirrors InstallOptions for Codex. Uninstall always removes
	// user-level entries; the field keeps the install inputs symmetric.
	CodexScope string
}

// Adapter is everything the Agent core needs from one AI Agent product.
type Adapter interface {
	// Descriptor identifies the product and adapter version.
	Descriptor() adapter.Descriptor
	// InstanceID identifies the product installation for one user home.
	InstanceID(home string) string
	// Capabilities reports per-event/action support for this user home.
	Capabilities(home string) []adapter.Capability
	// Discover scans one user home plus configured workspaces.
	Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot
	// Paths resolves the product config and Axivow-owned state paths.
	Paths(home, axivowStateDir string) InstallPaths
	// Install/Uninstall only touch Axivow-owned integration entries.
	Install(opts InstallOptions) error
	Uninstall(opts UninstallOptions) error
}

// ProjectRootsProvider is an optional capability: adapters that can enumerate
// project directories (for example paths recorded in ~/.claude.json) return
// them so the core can scan and report them even when the filesystem scan does
// not see a .claude/.agents directory.
type ProjectRootsProvider interface {
	ProjectRoots(home string) []string
}

// HookHandler is the optional synchronous-hook capability. Products without a
// validated hook runtime do not implement it; callers must report that
// explicitly instead of assuming hooks work.
type HookHandler interface {
	HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error
}

// HookGapRecorder is the optional capability to record a coverage gap for input
// the core never handed to the adapter (stdin read failure or the 1 MiB input
// limit). The record must never contain payload bytes; only the event name and
// a fixed reason are reported.
type HookGapRecorder interface {
	RecordHookGap(spoolPath, instanceID, eventName, reason string) error
}

// HookHandlerFor returns the adapter's hook handler when it implements one.
func HookHandlerFor(a Adapter) (HookHandler, bool) {
	h, ok := a.(HookHandler)
	return h, ok
}

// InstallChecker is the optional ability to decide, read-only, whether a full
// Install is actually needed. The per-user helper runs it every cycle so an
// already up-to-date product costs a cheap fingerprint read instead of a full
// install (Codex otherwise spawns `codex --version`). Implementations must not
// write any file and must return true whenever they are unsure; the caller then
// falls back to Install.
type InstallChecker interface {
	NeedsInstall(opts InstallOptions) bool
}

// PerUserInstaller marks products whose integration is installed into each
// user's own home rather than only the account that invoked the installer. The
// machine service uses this to enumerate real user homes; adapters without it
// keep the single-home install semantics.
type PerUserInstaller interface {
	InstallPerUser() bool
}

// PresenceChecker is the optional ability to tell whether a product is
// installed for one user home without writing anything. The all-users installer
// uses it to avoid creating product config directories for employees who do not
// use the product; adapters without it are installed for every enumerated home
// and rely on their own install guard.
type PresenceChecker interface {
	Present(home string) bool
}

// HomePreparer is the optional ability to create product-owned directories in a
// user home before Install writes into them. A root machine service must create
// these directories with the user as owner; otherwise the atomic settings write
// derives the wrong owner from a root-owned parent. Implementations must not
// change the ownership of directories that already existed.
type HomePreparer interface {
	PrepareHome(home string) error
}

// HookGateInput is the context an adapter needs to decide whether one hook
// invocation should run. EventName is the native event passed on the CLI;
// SpoolPath receives a coverage gap when the gate denies.
type HookGateInput struct {
	Home      string
	EventName string
	SpoolPath string
	// StateDir is the Axivow-owned state directory where per-product
	// integration markers live. Empty means the caller could not resolve it and
	// the gate must report the integration as unknown instead of guessing.
	StateDir   string
	InstanceID string
}

// HookGate is the optional ability to reject a hook invocation before any
// payload is inspected or any decision is written (for example when the
// product integration is disabled, not installed, or the recorded client
// version is below the supported minimum). A disallowed invocation must exit 0
// without output so a stale hook entry never blocks the product, and the
// implementation records a coverage gap instead of failing silently.
type HookGate interface {
	HookAllowed(in HookGateInput) (allowed bool, reason string)
}

// InstallOutcome statuses. Callers must never report "installed" when an
// adapter actually skipped work.
const (
	InstallStatusInstalled = "installed"
	InstallStatusSkipped   = "skipped"
	InstallStatusPartial   = "partial"
)

// InstallOutcome describes what an adapter actually wrote during Install.
type InstallOutcome struct {
	Status string
	Reason string
	Paths  []string
}

// InstallOutcomeReporter is the optional ability to describe the last Install
// result. Adapters that can skip or partially install implement it so CLI
// output stays honest; the base Adapter interface remains unchanged.
type InstallOutcomeReporter interface {
	LastInstallOutcome() InstallOutcome
}

// CapabilitiesWithSettings is the optional deployment-aware capability report.
// Products whose capability facts depend on the Agent's integration settings
// (for example Hermes shell hooks being disabled) implement it; callers must
// fall back to Adapter.Capabilities when it is absent.
type CapabilitiesWithSettings interface {
	CapabilitiesWithSettings(home string, settings HookSettings) []adapter.Capability
}

// Registry holds adapters by product ID. It is safe for concurrent use.
type Registry struct {
	mu       sync.RWMutex
	adapters map[adapter.ProductID]Adapter
}

func NewRegistry() *Registry {
	return &Registry{adapters: make(map[adapter.ProductID]Adapter)}
}

func (r *Registry) Register(a Adapter) error {
	if a == nil {
		return fmt.Errorf("adapter 不能为空")
	}
	id := a.Descriptor().ID
	if id == "" {
		return fmt.Errorf("adapter 产品 ID 不能为空")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.adapters[id]; exists {
		return fmt.Errorf("adapter %q 已注册", id)
	}
	r.adapters[id] = a
	return nil
}

func (r *Registry) Get(id adapter.ProductID) (Adapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[id]
	return a, ok
}

// List returns registered product IDs in stable order.
func (r *Registry) List() []adapter.ProductID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]adapter.ProductID, 0, len(r.adapters))
	for id := range r.adapters {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

var (
	defaultOnce     sync.Once
	defaultRegistry *Registry
)

// DefaultAdapters returns the process-wide registry preloaded with every
// built-in product adapter. It is the single place that names concrete
// products; the Agent core resolves adapters only through this registry.
// Callers must not register additional adapters into the returned instance.
func DefaultAdapters() *Registry {
	defaultOnce.Do(func() {
		r := NewRegistry()
		// Built-in adapters cannot fail to register; ignore the impossible error.
		_ = r.Register(NewClaudeCode())
		_ = r.Register(NewCodex())
		_ = r.Register(NewCline())
		_ = r.Register(NewCursor())
		_ = r.Register(NewKiloCode())
		_ = r.Register(NewOpenClaw())
		_ = r.Register(NewQoder())
		_ = r.Register(NewQoderCN())
		_ = r.Register(NewWorkBuddy())
		_ = r.Register(NewHermes())
		_ = r.Register(NewDeepSeekHarness())
		_ = r.Register(&Antigravity{})
		defaultRegistry = r
	})
	return defaultRegistry
}
