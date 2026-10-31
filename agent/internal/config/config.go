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

// IntegrationsConfig holds per-product install switches and hook budgets. Each
// product owns its own block so a change to one never implies another.
type IntegrationsConfig struct {
	Codex CodexIntegrationConfig `yaml:"codex"`
	Cline ClineIntegrationConfig `yaml:"cline"`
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

// DiscoveryConfig lists extra workspace roots to scan for project-level
// settings, MCP declarations, Skills and prompts.
type DiscoveryConfig struct {
	WorkspaceRoots []string `yaml:"workspace_roots"`
	// UserHomesGlob scans other users' home directories for Claude Code
	// assets when the machine service runs as root/SYSTEM. Empty means only
	// the daemon's own home directory is scanned.
	UserHomesGlob string `yaml:"user_homes_glob"`
	// ProjectScanDepth bounds the walk under each home that looks for project
	// agent directories (.claude/.agents) and .mcp.json files. nil uses the
	// default (5); 0 disables the filesystem scan while configured
	// workspace_roots still apply.
	ProjectScanDepth *int `yaml:"project_scan_depth"`
	// ProjectScanMaxDirs caps directories visited per scan root so a large
	// home directory cannot stall asset discovery.
	ProjectScanMaxDirs int `yaml:"project_scan_max_dirs"`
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
	cfg.applyDefaults()
	cfg.State.IdentityDir = resolve(base, cfg.State.IdentityDir)
	cfg.State.PolicyCacheFile = resolve(base, cfg.State.PolicyCacheFile)
	cfg.State.EventSpoolFile = resolve(base, cfg.State.EventSpoolFile)
	if cfg.Backend.GRPCTLS.CAFile != "" {
		cfg.Backend.GRPCTLS.CAFile = resolve(base, cfg.Backend.GRPCTLS.CAFile)
	}
	for i, root := range cfg.Discovery.WorkspaceRoots {
		cfg.Discovery.WorkspaceRoots[i] = resolve(base, root)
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
	if c.Integrations.Codex.HookTimeoutSeconds == 0 {
		c.Integrations.Codex.HookTimeoutSeconds = 10
	}
	if c.Integrations.Codex.HookTimeoutShortSeconds == 0 {
		c.Integrations.Codex.HookTimeoutShortSeconds = 3
	}
	if c.Integrations.Cline.InstallScope == "" {
		c.Integrations.Cline.InstallScope = "global"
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
	if err := validateRange("integrations.codex.hook_timeout_seconds", c.Integrations.Codex.HookTimeoutSeconds, 1, 120); err != nil {
		return err
	}
	if err := validateRange("integrations.codex.hook_timeout_short_seconds", c.Integrations.Codex.HookTimeoutShortSeconds, 1, 3); err != nil {
		return err
	}
	if err := validateClineIntegration(c.Integrations.Cline); err != nil {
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
