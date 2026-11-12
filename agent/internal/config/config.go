package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform/egress"
	"go.yaml.in/yaml/v3"
)

type Config struct {
	Backend      BackendConfig      `yaml:"backend"`
	State        StateConfig        `yaml:"state"`
	Discovery    DiscoveryConfig    `yaml:"discovery"`
	Runtime      RuntimeConfig      `yaml:"runtime"`
	Probe        ProbeConfig        `yaml:"probe"`
	Integrations IntegrationsConfig `yaml:"integrations"`
}

// IntegrationsConfig holds per-product hook installation settings and install
// switches. Product adapters are the only consumers; core discovery, inventory
// and policy stay product-agnostic.
type IntegrationsConfig struct {
	Cursor    CursorIntegrationConfig    `yaml:"cursor"`
	Codex     CodexIntegrationConfig     `yaml:"codex"`
	Kilocode  KilocodeIntegrationConfig  `yaml:"kilocode"`
	OpenClaw  OpenClawIntegrationConfig  `yaml:"openclaw"`
	Qoder     QoderIntegrationConfig     `yaml:"qoder"`
	QoderCN   QoderIntegrationConfig     `yaml:"qoder_cn"`
	WorkBuddy WorkBuddyIntegrationConfig `yaml:"workbuddy"`
	Hermes    HermesIntegrationConfig    `yaml:"hermes"`
	Cline     ClineIntegrationConfig     `yaml:"cline"`

	DeepSeekHarness DeepSeekHarnessIntegrationConfig `yaml:"deepseek_harness"`
}

// DeepSeekHarnessIntegrationConfig controls the Axivow Cordis bundle installed
// into one Harness profile. Plugin installation is an explicit opt-in: Enabled
// defaults to false so the Agent never writes into a Harness profile unless the
// deployment asks for it.
type DeepSeekHarnessIntegrationConfig struct {
	Enabled bool `yaml:"enabled"`
	// Home overrides the Harness home. Empty resolves DSH_HOME for the current
	// user, otherwise <user home>/.dsh.
	Home string `yaml:"home"`
	// Profile is the Harness profile whose bundle list Axivow manages. Empty
	// defaults to "web".
	Profile string `yaml:"profile"`
	// BinaryPath points at a dsh CLI that is not on PATH. Absolute.
	BinaryPath string `yaml:"binary_path"`
	// HookTimeoutSeconds bounds one synchronous bridge decision (1–30).
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
	// FailClosed denies at the two synchronous control points when neither the
	// helper nor the CLI can answer. Observe mode always allows.
	FailClosed bool `yaml:"fail_closed"`
	// MaxObserveInflight bounds fallback CLI subprocesses for observations.
	MaxObserveInflight int `yaml:"max_observe_inflight"`
	// TrustControlPoints asserts that both synchronous control points were
	// verified on the target Harness build, allowing policies and builtin rules
	// to actually deny. Default false keeps them at would_block.
	TrustControlPoints bool `yaml:"trust_control_points"`
}

// IsEnabled reports whether DeepSeek Harness bundle installation is enabled;
// the zero value is disabled (explicit opt-in).
func (c DeepSeekHarnessIntegrationConfig) IsEnabled() bool {
	return c.Enabled
}

// HermesIntegrationConfig configures Hermes shell-hook integration. Shell hooks
// are an explicit opt-in: Enabled defaults to false so the Agent never rewrites
// a product's configuration without the user asking for it. FailClosed is the
// only fail-closed source: the hook process reads it from --config and never
// from a CLI flag or environment variable.
type HermesIntegrationConfig struct {
	Enabled            bool `yaml:"enabled"`
	HookTimeoutSeconds int  `yaml:"hook_timeout_seconds"`
	FailClosed         bool `yaml:"fail_closed"`
}

// ClineIntegrationConfig controls Cline hook script installation. Enabled is a
// pointer so a missing key means enabled instead of Go's zero value (false).
type ClineIntegrationConfig struct {
	Enabled *bool `yaml:"enabled"`
	// InstallScope selects the hook directory: "global" (<Documents>/Cline/Hooks)
	// or "workspace" (one <workspace>/.clinerules/hooks per workspace root).
	InstallScope string `yaml:"install_scope"`
	// WorkspaceRoots are required and must be absolute when InstallScope is
	// "workspace". They are never resolved relative to the config file: an
	// ambiguous project path would install hooks where Cline does not scan.
	WorkspaceRoots []string `yaml:"workspace_roots"`
	// ManageHooksEnabled allows Axivow to atomically set Cline's hooksEnabled
	// switch when hooks are disabled. The original value is recorded and
	// restored on uninstall. Defaults to false (read-only).
	ManageHooksEnabled bool `yaml:"manage_hooks_enabled"`
}

// IsEnabled reports whether Cline integration installation is enabled; the
// absent key defaults to enabled.
func (c ClineIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// IsEnabled reports whether Hermes shell-hook installation is enabled; the
// zero value is disabled (explicit opt-in).
func (c HermesIntegrationConfig) IsEnabled() bool {
	return c.Enabled
}

// defaultWorkBuddyHookTimeoutSeconds is the handler timeout written into
// WorkBuddy settings.json when hook_timeout_seconds is omitted. Community
// reports cap some host-side events near 10 seconds, and Axivow hooks target
// well under 2 seconds.
const defaultWorkBuddyHookTimeoutSeconds = 10

// WorkBuddyIntegrationConfig controls WorkBuddy hooks installation. Enabled is
// a pointer so a missing key means enabled instead of Go's zero value (false);
// enabled=false only skips installation, uninstall always cleans Axivow-owned
// entries.
type WorkBuddyIntegrationConfig struct {
	Enabled *bool `yaml:"enabled"`
	// HookTimeoutSeconds is the timeout of each Axivow handler in WorkBuddy
	// settings.json. Range 1..120 seconds; zero selects the default.
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
}

// IsEnabled reports whether WorkBuddy hooks installation is enabled; the
// absent key defaults to enabled.
func (c WorkBuddyIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// Validate applies the default timeout and enforces the 1..120 second range.
func (c *WorkBuddyIntegrationConfig) Validate() error {
	if c.HookTimeoutSeconds == 0 {
		c.HookTimeoutSeconds = defaultWorkBuddyHookTimeoutSeconds
	}
	if c.HookTimeoutSeconds < 1 || c.HookTimeoutSeconds > 120 {
		return fmt.Errorf("integrations.workbuddy.hook_timeout_seconds 必须在 1–120 之间，实际 %d", c.HookTimeoutSeconds)
	}
	return nil
}

// CursorIntegrationConfig controls where Axivow installs Cursor hooks. Scope
// defaults to "both"; enabled defaults to true so an omitted block keeps the
// documented behaviour.
type CursorIntegrationConfig struct {
	// Enabled=false keeps discovery and capability reporting but writes no
	// hooks.json and makes the hook subcommand exit 0 without a decision.
	Enabled *bool `yaml:"enabled"`
	// Scope is both|project|user. Both installs the user-level file and one
	// file per project root; Cursor executes duplicates and the adapter
	// deduplicates events by native identity.
	Scope string `yaml:"scope"`
	// ProjectRoots overrides discovery.workspace_roots when non-empty. Missing
	// roots are skipped and recorded in the integration state.
	ProjectRoots []string `yaml:"project_roots"`
	// HookTimeoutSeconds is written into every managed hooks.json entry
	// (1..120). Cursor does not document a stable default, so it is explicit;
	// an omitted value defaults to 10 while an explicit 0 is rejected.
	HookTimeoutSeconds *int `yaml:"hook_timeout_seconds"`
	// FailClosed makes Cursor block on crash, timeout or a non-zero exit. It
	// can lock the IDE when the Agent is unavailable.
	FailClosed bool `yaml:"fail_closed"`
}

// IsEnabled reports the effective enabled flag (default true).
func (c CursorIntegrationConfig) IsEnabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// TimeoutSeconds reports the effective hook timeout (default 10).
func (c CursorIntegrationConfig) TimeoutSeconds() int {
	if c.HookTimeoutSeconds == nil {
		return 10
	}
	return *c.HookTimeoutSeconds
}

// CursorProjectRoots returns cursor.project_roots when configured, otherwise
// the general discovery workspace roots.
func (c Config) CursorProjectRoots() []string {
	if len(c.Integrations.Cursor.ProjectRoots) > 0 {
		return c.Integrations.Cursor.ProjectRoots
	}
	return c.Discovery.WorkspaceRoots
}

// CodexIntegrationConfig controls Codex hooks.json installation. Enabled is a
// pointer so a missing key means enabled instead of Go's zero value (false).
type CodexIntegrationConfig struct {
	Enabled *bool `yaml:"enabled"`
	// HookTimeoutSeconds bounds every registered event handler except the
	// short-timeout ones. Range 1..120 seconds.
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
	// HookTimeoutShortSeconds bounds SessionEnd/Interrupt, which Codex itself
	// caps at 3 seconds. Range 1..3 seconds.
	HookTimeoutShortSeconds int `yaml:"hook_timeout_short_seconds"`
}

// IsEnabled reports whether Codex integration installation is enabled; the
// absent key defaults to enabled.
func (c CodexIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// KilocodeIntegrationConfig controls the global Kilo Code JS plugin. Axivow
// never edits Kilo's own configuration; only its own plugin file and state are
// written. Enabled is a pointer so a missing key means enabled.
type KilocodeIntegrationConfig struct {
	Enabled *bool `yaml:"enabled"`
	// PluginDir overrides the platform plugin directory. Empty resolves to
	// ~/.config/kilo/plugin (macOS/Linux) or os.UserConfigDir()/kilo/plugin
	// (Windows). Absolute paths only.
	PluginDir string `yaml:"plugin_dir"`
	// BinaryPath points at a Kilo binary that is not on PATH (for example a VS
	// Code bundled CLI). Absolute paths only.
	BinaryPath string `yaml:"binary_path"`
	// HookTimeoutMS bounds the synchronous helper call. Range 200..5000 ms.
	HookTimeoutMS int `yaml:"hook_timeout_ms"`
	// FallbackTimeoutMS bounds the CLI fallback. Range 500..10000 ms.
	FallbackTimeoutMS int `yaml:"fallback_timeout_ms"`
	// ObserveThrottleMS throttles observe events. nil selects the 1000 ms
	// default; an explicit 0 disables throttling. Range 0..60000 ms.
	ObserveThrottleMS *int `yaml:"observe_throttle_ms"`
}

// IsEnabled reports whether Kilo integration installation is enabled; the
// absent key defaults to enabled.
func (c KilocodeIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// OpenClawIntegrationConfig tunes the in-process OpenClaw bridge plugin.
type OpenClawIntegrationConfig struct {
	// HookTimeoutSeconds bounds each synchronous bridge decision.
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
	// MaxObserveInflight bounds concurrent observe-event subprocesses.
	MaxObserveInflight int `yaml:"max_observe_inflight"`
}

// QoderIntegrationConfig controls one Qoder CLI variant (international qoder or
// CN qoder-cn). Enabled is a pointer so a missing key means enabled.
type QoderIntegrationConfig struct {
	Enabled *bool `yaml:"enabled"`
	// ConfigDir overrides the product configuration directory (must be
	// absolute). Empty resolves QODER_CONFIG_DIR / ~/.qoder(-cn) per user.
	ConfigDir string `yaml:"config_dir"`
	// HookTimeoutSeconds bounds every installed hook handler (1..120 seconds).
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
}

// IsEnabled reports whether installation for this Qoder variant is enabled.
func (c QoderIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// DiscoveryConfig lists extra workspace roots to scan for project-level
// settings, MCP declarations, Skills and prompts.
type DiscoveryConfig struct {
	WorkspaceRoots []string `yaml:"workspace_roots"`
	// UserHomesGlob overrides the platform default user home pattern. Empty
	// selects DefaultUserHomesGlob when enumerate_user_homes is enabled.
	UserHomesGlob string `yaml:"user_homes_glob"`
	// EnumerateUserHomes scans every real user home on the machine when
	// user_homes_glob is empty. A machine service runs as root/SYSTEM, so
	// without this only the service account's home is scanned. nil uses the
	// default (true); an explicit false scans only the daemon's own home.
	EnumerateUserHomes *bool `yaml:"enumerate_user_homes"`
	// ProjectScanDepth bounds the walk under each home that looks for project
	// agent directories (.claude/.agents) and .mcp.json files. nil uses the
	// default (5); 0 disables the filesystem scan while configured
	// workspace_roots still apply.
	ProjectScanDepth *int `yaml:"project_scan_depth"`
	// ProjectScanMaxDirs caps directories visited per scan root so a large
	// home directory cannot stall asset discovery.
	ProjectScanMaxDirs int `yaml:"project_scan_max_dirs"`
}

// DefaultUserHomesGlob returns the platform's per-user home pattern.
func DefaultUserHomesGlob(goos string) string {
	switch goos {
	case "windows":
		return `C:\Users\*`
	case "darwin":
		return "/Users/*"
	default:
		return "/home/*"
	}
}

// EffectiveUserHomesGlob returns the glob consumers must scan: the explicit
// user_homes_glob, else the platform default when enumerate_user_homes is
// enabled (nil means enabled), else "". Discovery and capability probing share
// this rule so they cover the same user homes.
func (c DiscoveryConfig) EffectiveUserHomesGlob(goos string) string {
	if c.UserHomesGlob != "" {
		return c.UserHomesGlob
	}
	if c.EnumerateUserHomes != nil && !*c.EnumerateUserHomes {
		return ""
	}
	return DefaultUserHomesGlob(goos)
}

// RuntimeConfig holds bounded timing and capacity knobs. Every value has a
// validated range so a deployment can tune behaviour without code changes.
type RuntimeConfig struct {
	// HeartbeatSeconds is the interval between control-stream heartbeats.
	HeartbeatSeconds int `yaml:"heartbeat_seconds"`
	// DiscoveryIntervalSeconds is the periodic full asset scan interval.
	DiscoveryIntervalSeconds int `yaml:"discovery_interval_seconds"`
	// EventPollSeconds is how often the daemon drains user event spool files.
	EventPollSeconds int `yaml:"event_poll_seconds"`
	// UpgradeOfferTTLSeconds bounds how long an accepted offer may take.
	UpgradeOfferTTLSeconds int `yaml:"upgrade_offer_ttl_seconds"`
	// Egress configures OS-level outbound enforcement. It is independent of
	// product hooks: when enabled, the Agent applies firewall rules that still
	// block egress after a hook is bypassed. Only IP/CIDR + port rules are
	// supported; hostnames are rejected as unsupported.
	Egress EgressConfig `yaml:"egress"`
}

// EgressConfig is the local YAML form of runtime.egress. Disabled by default.
type EgressConfig struct {
	Enabled       bool          `yaml:"enabled"`
	DefaultAction string        `yaml:"default_action"`
	Rules         []egress.Rule `yaml:"rules"`
}

// Spec converts the YAML block into the platform-agnostic rule specification.
func (c EgressConfig) Spec() egress.Spec {
	rules := make([]egress.Rule, len(c.Rules))
	copy(rules, c.Rules)
	return egress.Spec{Enabled: c.Enabled, DefaultAction: c.DefaultAction, Rules: rules}
}

// ProbeConfig holds OS probe sampling intervals. Zero selects the documented
// default; values must stay within 1..3600 seconds.
type ProbeConfig struct {
	ProcessIntervalSeconds int `yaml:"process_interval_seconds"`
	SocketIntervalSeconds  int `yaml:"socket_interval_seconds"`
	FileReconcileSeconds   int `yaml:"file_reconcile_seconds"`
}

type BackendConfig struct {
	// Offline runs the Agent without a Control Plane: no enrollment, no gRPC,
	// no uploads. Discovery snapshots and events are written to local files.
	// It exists for local/VM testing and never fabricates a backend success.
	Offline bool `yaml:"offline"`
	// AllowPlaintext permits a non-loopback http:// endpoint. The enrollment
	// code and device token would travel in clear text; use only in a lab.
	AllowPlaintext bool `yaml:"allow_plaintext"`
	// Endpoint is the HTTPS base URL of the Control Plane (enrollment, upload).
	Endpoint string `yaml:"endpoint"`
	// GRPCAddr is the host:port of the Agent gRPC control stream. The Agent
	// authenticates each RPC with its Bearer token; no client certificate is used.
	GRPCAddr string `yaml:"grpc_addr"`
	// GRPCTLS optionally protects the control stream with server TLS. It is
	// disabled by default for loopback development and must be enabled when the
	// gRPC listener is reachable over a network.
	GRPCTLS GRPCTLSConfig `yaml:"grpc_tls"`
}

// GRPCTLSConfig configures the client side of the gRPC TLS channel.
type GRPCTLSConfig struct {
	Enabled    bool   `yaml:"enabled"`
	CAFile     string `yaml:"ca_file"`
	ServerName string `yaml:"server_name"`
}

// StateConfig holds local state paths. Relative paths are resolved against the
// config file's directory; identity material is written with 0600 permissions
// and the shared policy cache with 0644 so per-user hooks can read it.
type StateConfig struct {
	IdentityDir     string `yaml:"identity_dir"`
	PolicyCacheFile string `yaml:"policy_cache_file"`
	EventSpoolFile  string `yaml:"event_spool_file"`
	// EventSpoolGlob matches per-user hook event files (for example
	// /Users/*/.axivow/events.jsonl). When set, the daemon tails every match in
	// addition to EventSpoolFile.
	EventSpoolGlob string `yaml:"event_spool_glob"`
	// SpoolMaxBytes bounds the encrypted upload queue.
	SpoolMaxBytes int64 `yaml:"spool_max_bytes"`
	// EventFileMaxBytes bounds each on-disk hook event file.
	EventFileMaxBytes int64 `yaml:"event_file_max_bytes"`
}

// Resolved paths, populated by Load.
func (c Config) IdentityDirPath() string { return c.State.IdentityDir }
func (c Config) PolicyCachePath() string { return c.State.PolicyCacheFile }
func (c Config) EventSpoolPath() string  { return c.State.EventSpoolFile }

func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("打开配置文件 %q: %w", path, err)
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)

	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("解析 YAML 配置文件 %q: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, fmt.Errorf("配置文件 %q 只能包含一个 YAML 文档", path)
		}
		return Config{}, fmt.Errorf("读取配置文件 %q: %w", path, err)
	}
	base := filepath.Dir(path)
	cfg.State.IdentityDir = resolve(base, cfg.State.IdentityDir)
	cfg.State.PolicyCacheFile = resolve(base, cfg.State.PolicyCacheFile)
	cfg.State.EventSpoolFile = resolve(base, cfg.State.EventSpoolFile)
	if cfg.Backend.GRPCTLS.CAFile != "" {
		cfg.Backend.GRPCTLS.CAFile = resolve(base, cfg.Backend.GRPCTLS.CAFile)
	}
	for i, root := range cfg.Discovery.WorkspaceRoots {
		cfg.Discovery.WorkspaceRoots[i] = resolve(base, root)
	}
	for i, root := range cfg.Integrations.Cursor.ProjectRoots {
		cfg.Integrations.Cursor.ProjectRoots[i] = resolve(base, root)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("校验配置文件 %q: %w", path, err)
	}
	return cfg, nil
}

// applyDefaults fills bounded operational defaults. Explicit YAML values are
// validated afterwards; defaults never come from environment variables.
func (c *Config) applyDefaults() {
	if c.Runtime.HeartbeatSeconds == 0 {
		c.Runtime.HeartbeatSeconds = 30
	}
	if c.Runtime.DiscoveryIntervalSeconds == 0 {
		c.Runtime.DiscoveryIntervalSeconds = 900
	}
	if c.Runtime.EventPollSeconds == 0 {
		c.Runtime.EventPollSeconds = 2
	}
	if c.Runtime.UpgradeOfferTTLSeconds == 0 {
		c.Runtime.UpgradeOfferTTLSeconds = 24 * 60 * 60
	}
	if c.State.SpoolMaxBytes == 0 {
		c.State.SpoolMaxBytes = 512 << 20
	}
	if c.State.EventFileMaxBytes == 0 {
		c.State.EventFileMaxBytes = 8 << 20
	}
	if c.Discovery.ProjectScanDepth == nil {
		depth := 5
		c.Discovery.ProjectScanDepth = &depth
	}
	if c.Discovery.EnumerateUserHomes == nil {
		enabled := true
		c.Discovery.EnumerateUserHomes = &enabled
	}
	if c.Discovery.ProjectScanMaxDirs == 0 {
		c.Discovery.ProjectScanMaxDirs = 12000
	}
	if c.Probe.ProcessIntervalSeconds == 0 {
		c.Probe.ProcessIntervalSeconds = 5
	}
	if c.Probe.SocketIntervalSeconds == 0 {
		c.Probe.SocketIntervalSeconds = 15
	}
	if c.Probe.FileReconcileSeconds == 0 {
		c.Probe.FileReconcileSeconds = 30
	}
	if c.Integrations.Cursor.Scope == "" {
		c.Integrations.Cursor.Scope = "both"
	}
	if c.Integrations.Cursor.HookTimeoutSeconds == nil {
		timeout := 10
		c.Integrations.Cursor.HookTimeoutSeconds = &timeout
	}
	if c.Integrations.Codex.HookTimeoutSeconds == 0 {
		c.Integrations.Codex.HookTimeoutSeconds = 10
	}
	if c.Integrations.Codex.HookTimeoutShortSeconds == 0 {
		c.Integrations.Codex.HookTimeoutShortSeconds = 3
	}
	if c.Integrations.Kilocode.HookTimeoutMS == 0 {
		c.Integrations.Kilocode.HookTimeoutMS = 1500
	}
	if c.Integrations.Kilocode.FallbackTimeoutMS == 0 {
		c.Integrations.Kilocode.FallbackTimeoutMS = 3000
	}
	if c.Integrations.Kilocode.ObserveThrottleMS == nil {
		throttle := 1000
		c.Integrations.Kilocode.ObserveThrottleMS = &throttle
	}
	if c.Integrations.OpenClaw.HookTimeoutSeconds == 0 {
		c.Integrations.OpenClaw.HookTimeoutSeconds = 5
	}
	if c.Integrations.OpenClaw.MaxObserveInflight == 0 {
		c.Integrations.OpenClaw.MaxObserveInflight = 16
	}
	if c.Integrations.Qoder.HookTimeoutSeconds == 0 {
		c.Integrations.Qoder.HookTimeoutSeconds = 10
	}
	if c.Integrations.QoderCN.HookTimeoutSeconds == 0 {
		c.Integrations.QoderCN.HookTimeoutSeconds = 10
	}
	if c.Integrations.WorkBuddy.HookTimeoutSeconds == 0 {
		c.Integrations.WorkBuddy.HookTimeoutSeconds = defaultWorkBuddyHookTimeoutSeconds
	}
	if c.Integrations.Hermes.HookTimeoutSeconds == 0 {
		c.Integrations.Hermes.HookTimeoutSeconds = 10
	}
	if c.Integrations.Cline.InstallScope == "" {
		c.Integrations.Cline.InstallScope = "global"
	}
	if c.Integrations.DeepSeekHarness.Profile == "" {
		c.Integrations.DeepSeekHarness.Profile = "web"
	}
	if c.Integrations.DeepSeekHarness.HookTimeoutSeconds == 0 {
		c.Integrations.DeepSeekHarness.HookTimeoutSeconds = 5
	}
	if c.Integrations.DeepSeekHarness.MaxObserveInflight == 0 {
		c.Integrations.DeepSeekHarness.MaxObserveInflight = 16
	}
}

func resolve(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

func (c Config) Validate() error {
	if !c.Backend.Offline {
		endpoint, err := url.ParseRequestURI(c.Backend.Endpoint)
		if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
			return fmt.Errorf("backend.endpoint 必须是包含主机名且不含凭证、查询参数的 http/https URL")
		}
		if endpoint.Scheme != "https" && !isLoopbackHost(endpoint.Hostname()) && !c.Backend.AllowPlaintext {
			return fmt.Errorf("backend.endpoint 对非回环地址必须使用 https；实验环境可显式设置 backend.allow_plaintext: true（令牌会明文传输）")
		}
		if err := validateHostPort(c.Backend.GRPCAddr); err != nil {
			return err
		}
	}
	if c.State.IdentityDir == "" || c.State.PolicyCacheFile == "" || c.State.EventSpoolFile == "" {
		return fmt.Errorf("state 缺少 identity_dir/policy_cache_file/event_spool_file")
	}
	if err := validateRange("runtime.heartbeat_seconds", c.Runtime.HeartbeatSeconds, 5, 300); err != nil {
		return err
	}
	if err := validateRange("runtime.discovery_interval_seconds", c.Runtime.DiscoveryIntervalSeconds, 60, 86400); err != nil {
		return err
	}
	if err := validateRange("runtime.event_poll_seconds", c.Runtime.EventPollSeconds, 1, 60); err != nil {
		return err
	}
	if err := validateRange("runtime.upgrade_offer_ttl_seconds", c.Runtime.UpgradeOfferTTLSeconds, 300, 604800); err != nil {
		return err
	}
	if err := egress.ValidateSpec(c.Runtime.Egress.Spec()); err != nil {
		return err
	}
	if c.State.SpoolMaxBytes < 1<<20 || c.State.SpoolMaxBytes > 4<<30 {
		return fmt.Errorf("state.spool_max_bytes 必须在 1 MiB 到 4 GiB 之间")
	}
	if c.State.EventFileMaxBytes < 64<<10 || c.State.EventFileMaxBytes > 256<<20 {
		return fmt.Errorf("state.event_file_max_bytes 必须在 64 KiB 到 256 MiB 之间")
	}
	if c.Discovery.ProjectScanDepth != nil && (*c.Discovery.ProjectScanDepth < 0 || *c.Discovery.ProjectScanDepth > 8) {
		return fmt.Errorf("discovery.project_scan_depth 必须在 0 到 8 之间（0 关闭扫描），实际 %d", *c.Discovery.ProjectScanDepth)
	}
	if c.Discovery.ProjectScanMaxDirs < 100 || c.Discovery.ProjectScanMaxDirs > 200000 {
		return fmt.Errorf("discovery.project_scan_max_dirs 必须在 100 到 200000 之间，实际 %d", c.Discovery.ProjectScanMaxDirs)
	}
	if c.Backend.GRPCTLS.Enabled && c.Backend.GRPCTLS.CAFile != "" {
		if _, err := os.Stat(c.Backend.GRPCTLS.CAFile); err != nil {
			return fmt.Errorf("backend.grpc_tls.ca_file 不可读: %w", err)
		}
	}
	for name, value := range map[string]int{
		"probe.process_interval_seconds": c.Probe.ProcessIntervalSeconds,
		"probe.socket_interval_seconds":  c.Probe.SocketIntervalSeconds,
		"probe.file_reconcile_seconds":   c.Probe.FileReconcileSeconds,
	} {
		if value != 0 && (value < 1 || value > 3600) {
			return fmt.Errorf("%s 必须在 1 到 3600 之间（0 表示默认），实际 %d", name, value)
		}
	}
	if err := validateRange("integrations.hermes.hook_timeout_seconds", c.Integrations.Hermes.HookTimeoutSeconds, 1, 120); err != nil {
		return err
	}
	switch c.Integrations.Cursor.Scope {
	case "both", "project", "user":
	default:
		return fmt.Errorf("integrations.cursor.scope 必须是 both/project/user，实际 %q", c.Integrations.Cursor.Scope)
	}
	if err := validateRange("integrations.cursor.hook_timeout_seconds", c.Integrations.Cursor.TimeoutSeconds(), 1, 120); err != nil {
		return err
	}
	if err := validateRange("integrations.codex.hook_timeout_seconds", c.Integrations.Codex.HookTimeoutSeconds, 1, 120); err != nil {
		return err
	}
	if err := validateRange("integrations.codex.hook_timeout_short_seconds", c.Integrations.Codex.HookTimeoutShortSeconds, 1, 3); err != nil {
		return err
	}
	if err := validateRange("integrations.kilocode.hook_timeout_ms", c.Integrations.Kilocode.HookTimeoutMS, 200, 5000); err != nil {
		return err
	}
	if err := validateRange("integrations.kilocode.fallback_timeout_ms", c.Integrations.Kilocode.FallbackTimeoutMS, 500, 10000); err != nil {
		return err
	}
	if c.Integrations.Kilocode.ObserveThrottleMS != nil {
		if err := validateRange("integrations.kilocode.observe_throttle_ms", *c.Integrations.Kilocode.ObserveThrottleMS, 0, 60000); err != nil {
			return err
		}
	}
	for name, path := range map[string]string{
		"integrations.kilocode.plugin_dir":  c.Integrations.Kilocode.PluginDir,
		"integrations.kilocode.binary_path": c.Integrations.Kilocode.BinaryPath,
	} {
		if path != "" && !filepath.IsAbs(path) {
			return fmt.Errorf("%s 必须是绝对路径，实际 %q", name, path)
		}
	}
	if err := validateRange("integrations.openclaw.hook_timeout_seconds", c.Integrations.OpenClaw.HookTimeoutSeconds, 1, 30); err != nil {
		return err
	}
	if err := validateRange("integrations.openclaw.max_observe_inflight", c.Integrations.OpenClaw.MaxObserveInflight, 1, 64); err != nil {
		return err
	}
	if err := validateRange("integrations.qoder.hook_timeout_seconds", c.Integrations.Qoder.HookTimeoutSeconds, 1, 120); err != nil {
		return err
	}
	if err := validateRange("integrations.qoder_cn.hook_timeout_seconds", c.Integrations.QoderCN.HookTimeoutSeconds, 1, 120); err != nil {
		return err
	}
	for name, dir := range map[string]string{
		"integrations.qoder.config_dir":    c.Integrations.Qoder.ConfigDir,
		"integrations.qoder_cn.config_dir": c.Integrations.QoderCN.ConfigDir,
	} {
		if dir != "" && !filepath.IsAbs(dir) {
			return fmt.Errorf("%s 必须是绝对路径，实际 %q", name, dir)
		}
	}
	if err := c.Integrations.WorkBuddy.Validate(); err != nil {
		return err
	}
	if err := validateClineIntegration(c.Integrations.Cline); err != nil {
		return err
	}
	if err := validateDeepSeekHarnessIntegration(c.Integrations.DeepSeekHarness); err != nil {
		return err
	}
	return nil
}

// validateDeepSeekHarnessIntegration enforces one safe profile segment and the
// bounded plugin budgets. A profile name with separators could escape the
// Harness profiles directory; absolute paths are required for overrides.
func validateDeepSeekHarnessIntegration(c DeepSeekHarnessIntegrationConfig) error {
	profile := strings.TrimSpace(c.Profile)
	if profile == "" || profile == "." || profile == ".." {
		return fmt.Errorf("integrations.deepseek_harness.profile 无效：%q", c.Profile)
	}
	for _, r := range profile {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return fmt.Errorf("integrations.deepseek_harness.profile 只能包含字母、数字、点、下划线和连字符，实际 %q", c.Profile)
		}
	}
	for name, path := range map[string]string{
		"integrations.deepseek_harness.home":        c.Home,
		"integrations.deepseek_harness.binary_path": c.BinaryPath,
	} {
		if path != "" && !filepath.IsAbs(path) {
			return fmt.Errorf("%s 必须是绝对路径，实际 %q", name, path)
		}
	}
	if err := validateRange("integrations.deepseek_harness.hook_timeout_seconds", c.HookTimeoutSeconds, 1, 30); err != nil {
		return err
	}
	if err := validateRange("integrations.deepseek_harness.max_observe_inflight", c.MaxObserveInflight, 1, 64); err != nil {
		return err
	}
	return nil
}

// validateClineIntegration enforces the install-scope enum and the conditional
// workspace_roots requirement. Roots must always be absolute so a path typo
// cannot silently install hooks into an unresolvable directory.
func validateClineIntegration(c ClineIntegrationConfig) error {
	switch c.InstallScope {
	case "global", "workspace":
	default:
		return fmt.Errorf("integrations.cline.install_scope 必须是 global 或 workspace，实际 %q", c.InstallScope)
	}
	if c.InstallScope == "workspace" && len(c.WorkspaceRoots) == 0 {
		return fmt.Errorf("integrations.cline.workspace_roots 在 install_scope=workspace 时必填")
	}
	for i, root := range c.WorkspaceRoots {
		if root == "" || !filepath.IsAbs(root) {
			return fmt.Errorf("integrations.cline.workspace_roots[%d] 必须是绝对路径，实际 %q", i, root)
		}
	}
	return nil
}

func validateRange(name string, value, min, max int) error {
	if value < min || value > max {
		return fmt.Errorf("%s 必须在 %d 到 %d 之间，实际 %d", name, min, max, value)
	}
	return nil
}

// isLoopbackHost reports whether host resolves syntactically to the local
// machine. It does not perform DNS resolution.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func validateHostPort(addr string) error {
	if addr == "" {
		return errors.New("backend.grpc_addr 为必填项")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return fmt.Errorf("backend.grpc_addr 格式无效: %v", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("backend.grpc_addr 端口必须在 1 到 65535 之间")
	}
	return nil
}
