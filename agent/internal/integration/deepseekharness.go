package integration

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	discoverydeepseekharness "github.com/UzJu/Axivow/agent/internal/discovery/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// DeepSeekHarnessSettings maps integrations.deepseek_harness into the adapter.
type DeepSeekHarnessSettings struct {
	Enabled            bool
	Home               string
	Profile            string
	BinaryPath         string
	HookTimeoutSeconds int
	FailClosed         bool
	MaxObserveInflight int
	// TrustControlPoints marks the synchronous control points as verified on
	// the target Harness build. Empty/false keeps rules at would_block.
	TrustControlPoints bool
	// StateDir is the per-user Axivow state directory that holds the runtime
	// inventory cache (the event spool's directory). Empty falls back to
	// <home>/.axivow.
	StateDir string
}

// DeepSeekHarness adapts Harness discovery and its Cordis bundle to the
// product-neutral seam. The bundle calls the helper or the hook subcommand; this
// wrapper owns identity, discovery, installation and the hook gate.
type DeepSeekHarness struct {
	mu       sync.RWMutex
	adapter  *deepseekharness.Adapter
	settings DeepSeekHarnessSettings
}

// Compile-time proof that the DeepSeek Harness wrapper implements the
// product-neutral synchronous hook seam. Without this assertion a policy-type
// drift in the adapter silently makes HookHandlerFor return false while the
// build still succeeds: the helper answers 501, the CLI exits 1, the adapter
// never runs, and plugins configured with fail_closed deny every gate event.
var _ HookHandler = (*DeepSeekHarness)(nil)

func NewDeepSeekHarness() *DeepSeekHarness {
	return &DeepSeekHarness{adapter: deepseekharness.New()}
}

// Configure applies deployment settings. Call before serving events.
func (h *DeepSeekHarness) Configure(settings DeepSeekHarnessSettings) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.settings = settings
	h.adapter.Configure(deepseekharness.Configuration{
		Enabled:       settings.Enabled,
		Home:          settings.Home,
		Profile:       settings.Profile,
		BinaryPath:    settings.BinaryPath,
		RulesVerified: settings.TrustControlPoints,
	})
}

// ConfigureDeepSeekHarness applies settings to the registered adapter when
// present. Callers must run it before the daemon serves hook decisions.
func ConfigureDeepSeekHarness(registry *Registry, settings DeepSeekHarnessSettings) {
	if registry == nil {
		return
	}
	agentAdapter, ok := registry.Get("deepseek-harness")
	if !ok {
		return
	}
	if h, ok := agentAdapter.(*DeepSeekHarness); ok {
		h.Configure(settings)
	}
}

func (h *DeepSeekHarness) current() DeepSeekHarnessSettings {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.settings
}

func (h *DeepSeekHarness) Descriptor() adapter.Descriptor { return h.adapter.Descriptor() }

func (h *DeepSeekHarness) InstanceID(home string) string { return h.adapter.InstanceID(home) }

func (h *DeepSeekHarness) Capabilities(home string) []adapter.Capability {
	return h.adapter.Capabilities(home)
}

// resolved reads one configuration snapshot so a concurrent Configure cannot
// pair a new binary path with an old home or profile.
func (h *DeepSeekHarness) resolved(home string) (harnessHome, profile string, settings DeepSeekHarnessSettings) {
	settings = h.current()
	harnessHome = settings.Home
	if harnessHome == "" {
		harnessHome = deepseekharness.HarnessHome(home)
	}
	profile = settings.Profile
	if profile == "" {
		profile = deepseekharness.DefaultProfile
	}
	return harnessHome, profile, settings
}

func (h *DeepSeekHarness) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	harnessHome, profile, settings := h.resolved(home)
	// 运行时观察缓存跟随事件 spool 的用户目录。机器级服务扫描其他用户 home
	// 时不能用本进程的 spool 目录，否则永远找不到该用户的 cache；此时按安装
	// 约定退回 <home>/.axivow。
	stateDir := filepath.Join(home, ".axivow")
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(current) == filepath.Clean(home) && settings.StateDir != "" {
		stateDir = settings.StateDir
	}
	return discoverydeepseekharness.Discover(ctx, discoverydeepseekharness.Options{
		Home:        home,
		HarnessHome: harnessHome,
		Profile:     profile,
		BinaryPath:  settings.BinaryPath,
		Workspaces:  workspaces,
		StateDir:    stateDir,
	})
}

func (h *DeepSeekHarness) Paths(home, axivowStateDir string) InstallPaths {
	harnessHome, profile, _ := h.resolved(home)
	return InstallPaths{
		SettingsPath:     deepseekharness.ProfilePackagePath(harnessHome, profile),
		ProductStatePath: deepseekharness.StatePathFor(axivowStateDir, harnessHome, profile),
	}
}

// Install writes the Axivow bundle and registers it through dsh plugin. It never
// edits the Harness profile manifest or lockfile directly.
func (h *DeepSeekHarness) Install(opts InstallOptions) error {
	harnessHome, profile, settings := h.resolved(opts.Home)
	profile = firstNonEmpty(opts.ProductProfile, profile)
	return deepseekharness.Install(context.Background(), deepseekharness.InstallConfig{
		HarnessHome:        harnessHome,
		UserHome:           opts.Home,
		Profile:            profile,
		BinaryPath:         firstNonEmpty(opts.ProductBinaryPath, settings.BinaryPath),
		AgentBinary:        opts.ExePath,
		AxivowConfigPath:   opts.AxivowConfigPath,
		ProductStatePath:   opts.ProductStatePath,
		HelperStatePath:    opts.HelperStatePath,
		HookTimeoutSeconds: opts.HookTimeoutSeconds,
		FailClosed:         opts.PluginFailClosed,
		MaxObserveInflight: opts.MaxObserveInflight,
	})
}

func (h *DeepSeekHarness) Uninstall(opts UninstallOptions) error {
	_, _, settings := h.resolved(opts.Home)
	// An empty ProductProfile lets the adapter use the recorded state, which is
	// the authority for the home, profile and bundle directory.
	return deepseekharness.Uninstall(context.Background(), deepseekharness.InstallConfig{
		HarnessHome:      h.adapter.HarnessHome(opts.Home),
		UserHome:         opts.Home,
		Profile:          opts.ProductProfile,
		BinaryPath:       firstNonEmpty(opts.ProductBinaryPath, settings.BinaryPath),
		AxivowConfigPath: opts.AxivowConfigPath,
		ProductStatePath: opts.ProductStatePath,
	})
}

// HandleHook evaluates one bridge envelope inside the helper or hook process.
// The adapter method honours the enabled switch, so a loaded bundle cannot keep
// enforcing after the integration is turned off.
func (h *DeepSeekHarness) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return h.adapter.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}

// HookAllowed implements HookGate with file reads only. It gates on the
// installation, not on `enabled`: a disabled integration must still reach the
// handler, which answers an explicit allow and records a coverage gap. Skipping
// the process when disabled would produce empty output, and a configured
// fail_closed would then deny a deliberately switched-off integration.
func (h *DeepSeekHarness) HookAllowed(in HookGateInput) (bool, string) {
	reason := ""
	harnessHome, profile, settings := h.resolved(in.Home)
	if !settings.Enabled {
		// A disabled integration must be answered by the handler with an
		// explicit allow, whether or not a bundle is still installed. Skipping
		// here would produce empty output and let fail_closed deny a
		// deliberately switched-off integration.
		return true, ""
	}
	statePath := ""
	if in.StateDir != "" {
		statePath = deepseekharness.StatePathFor(in.StateDir, harnessHome, profile)
	}
	switch {
	case statePath == "":
		reason = "未解析 Axivow 状态目录，无法确认 DeepSeek Harness 集成"
	default:
		state, err := deepseekharness.ReadIntegrationState(statePath)
		if errors.Is(err, os.ErrNotExist) {
			// The configured profile changed after installation. Accept the
			// single bundle installation recorded for this Harness home so the
			// CLI fallback keeps matching what is actually registered.
			state, _, err = deepseekharness.FindInstalledState(in.StateDir, harnessHome, "")
		}
		switch {
		case err != nil:
			reason = "无法读取 DeepSeek Harness 安装状态：" + err.Error()
		case state == nil:
			reason = "DeepSeek Harness 集成未安装或状态缺失"
		case state.Mode != "bundle":
			reason = "DeepSeek Harness 集成未完成注册（mode=" + state.Mode + "）"
		case !deepseekharness.BundleResolved(state.ProfileDir, state.Profile):
			reason = "Harness profile 未解析到完整的 " + deepseekharness.AxivowBundleName
		}
	}
	if reason == "" {
		return true, ""
	}
	deepseekharness.RecordGateCoverageGap(in.SpoolPath, in.EventName, reason, in.InstanceID)
	return false, reason
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
