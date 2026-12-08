package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"go.yaml.in/yaml/v3"
)

// Duration parses a human-readable duration string (e.g. "30m", "12h") from
// YAML so the file stays readable while validation stays strict.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("无效的时长 %q: %w", s, err)
	}
	if parsed <= 0 {
		return fmt.Errorf("时长必须为正数: %q", s)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) D() time.Duration { return time.Duration(d) }

// Config is the Backend runtime configuration, loaded exclusively from a
// strictly validated YAML file. No environment variable overrides it.
type Config struct {
	Sandbox    SandboxRuntimeConfig `yaml:"sandbox"`
	ModelsFile string               `yaml:"models_file"`
	ModelsPath string               `yaml:"-"`
	Models     modelprovider.Config `yaml:"models"`
	// HTTPAddr is the single HTTP listener for the management API and the
	// agent-facing enrollment/Skill-upload endpoints. It is plain HTTP in the
	// default deployment because NGINX terminates browser TLS; it must never be
	// exposed directly to the public internet.
	HTTPAddr string `yaml:"http_addr"`
	// LocalUninstallTrustedTLSProxyIPs contains the exact, dedicated source IPs
	// of TLS termination proxies trusted for local uninstall password requests.
	LocalUninstallTrustedTLSProxyIPs []netip.Addr `yaml:"local_uninstall_trusted_tls_proxy_ips"`
	// GRPCAddr is the agent control-stream listener. gRPC does not use TLS
	// credentials; every stream is authenticated by the Agent Bearer token.
	GRPCAddr string `yaml:"grpc_addr"`
	TLS      TLS    `yaml:"tls"`
	// GRPCTLS optionally serves the Agent control stream over server TLS. It
	// is separate from the HTTP listener so a deployment can terminate browser
	// TLS at NGINX while still encrypting Agent gRPC traffic.
	GRPCTLS       TLS           `yaml:"grpc_tls"`
	Database      Database      `yaml:"database"`
	Session       Session       `yaml:"session"`
	Auth          Auth          `yaml:"auth"`
	Enrollment    Enrollment    `yaml:"enrollment"`
	Assets        Assets        `yaml:"assets"`
	Agent         Agent         `yaml:"agent"`
	AgentReleases AgentReleases `yaml:"agent_releases"`
	// Installer controls the reusable install key and generated install commands.
	Installer InstallerConfig `yaml:"installer"`
	// AgentRollout controls the automatic wave-advancement worker.
	AgentRollout  AgentRolloutConfig `yaml:"agent_rollout"`
	PolicySigning PolicySigning      `yaml:"policy_signing"`
	Gateway       GatewayControl     `yaml:"gateway"`
	DLP           DLPConfig          `yaml:"dlp"`
	// RuntimeJudgment controls asynchronous contextual adjudication. It reuses
	// the platform model configuration; ProfileID empty means the configured
	// default profile (for example an existing DeepSeek-v4-flash profile).
	RuntimeJudgment JudgmentConfig `yaml:"runtime_judgment"`
	// Audit controls the audit ledger export artifacts, retention and a
	// deployment-wide legal hold.
	Audit AuditConfig `yaml:"audit"`
	// AssessmentAuto controls Skill 自动评估、沙箱补建与相关容量参数。
	// enabled 与 sandbox 的触发设置只是组织未保存时的部署默认值。
	AssessmentAuto AssessmentAutoConfig `yaml:"assessment_auto"`
}

// AuditConfig controls audit ledger operations. ExportDir enables asynchronous
// signed exports when set; the effective path is resolved relative to the
// configuration file and must end up absolute. RetentionDays 0 disables
// retention cleanup (export-only mode). LegalHold true is a deployment-wide
// hold: the retention worker never deletes while it is set.
type AuditConfig struct {
	ExportDir     string `yaml:"export_dir"`
	ExportDirPath string `yaml:"-"`
	RetentionDays int    `yaml:"retention_days"`
	LegalHold     bool   `yaml:"legal_hold"`
}

const (
	maxAuditRetentionDays = 3650
)

// JudgmentConfig bounds one runtime adjudication request. It is optional and
// disabled by default; no model names are hardcoded here.
type JudgmentConfig struct {
	Enabled         bool   `yaml:"enabled"`
	ProfileID       string `yaml:"profile_id"`
	DataPolicy      string `yaml:"data_policy"`
	MaxEvents       int    `yaml:"max_events"`
	MaxInputTokens  int    `yaml:"max_input_tokens"`
	IntervalSeconds int    `yaml:"interval_seconds"`
	Shadow          bool   `yaml:"shadow"`
	// SessionMemory routes continuous session adjudication through the bounded
	// session memory snapshot. Disabled by default; enable after shadow
	// validation. Alert adjudication keeps the event-window path.
	SessionMemory SessionMemoryConfig `yaml:"session_memory"`
}

// SessionMemoryConfig bounds the memory context used by continuous session
// adjudication. It has its own token budget so enabling it does not change the
// alert-path context size.
type SessionMemoryConfig struct {
	Enabled            bool `yaml:"enabled"`
	RecentWindowEvents int  `yaml:"recent_window_events"`
	RelevanceLimit     int  `yaml:"relevance_limit"`
	MaxInputTokens     int  `yaml:"max_input_tokens"`
	// Summary controls the P1 semantic summary layer. It is generated only by
	// the Worker from bounded raw projections and never replaces source events.
	Summary SessionMemorySummaryConfig `yaml:"summary"`
}

// SessionMemorySummaryConfig bounds one semantic summary call. The summary is
// an index over original evidence; disabled by default.
type SessionMemorySummaryConfig struct {
	Enabled            bool   `yaml:"enabled"`
	ProfileID          string `yaml:"profile_id"`
	SegmentEvents      int    `yaml:"segment_events"`
	SegmentBytes       int    `yaml:"segment_bytes"`
	MaxCallsPerSession int    `yaml:"max_calls_per_session"`
	MaxInputTokens     int    `yaml:"max_input_tokens"`
	IdleTimeoutSeconds int    `yaml:"idle_timeout_seconds"`
}

// DLPConfig controls endpoint DLP sample capture. CaptureOriginal is the
// deployment default used by the console toggle and by newly rendered
// sensitive policies; Agents also capture truncated samples by default when no
// platform sensitive policy has been delivered. Samples are only readable
// through the permission-gated reveal endpoint.
type DLPConfig struct {
	CaptureOriginal bool `yaml:"capture_original"`
}

// GatewayControl configures the AI Security Gateway control plane. The gateway
// fetches signed bundles from /api/v1/gateway/bundles with this bearer token.
// Empty TokenFile disables the bundle endpoint.
type GatewayControl struct {
	TokenFile string `yaml:"token_file"`
	TokenPath string `yaml:"-"`
	// Scoped service tokens optionally separate the bundle, provider-credential
	// and ingest endpoints from the main token. An empty field falls back to
	// token_file, so existing single-token deployments keep working unchanged.
	// A configured file that is missing or empty fails startup instead of
	// silently falling back.
	BundleTokenFile     string `yaml:"bundle_token_file"`
	BundleTokenPath     string `yaml:"-"`
	CredentialTokenFile string `yaml:"credential_token_file"`
	CredentialTokenPath string `yaml:"-"`
	IngestTokenFile     string `yaml:"ingest_token_file"`
	IngestTokenPath     string `yaml:"-"`
	// KEKFile enables envelope encryption for provider credentials and
	// captured gateway trace bodies. Without it, bodies are never persisted.
	KEKFile string `yaml:"kek_file"`
	KEKPath string `yaml:"-"`
	// PreviousKEKFile optionally holds the KEK used before a rotation. It only
	// opens ciphertext written with the old key; new writes always use
	// KEKFile. Empty or omitted means no rotation is in progress, preserving
	// the single-key behavior.
	PreviousKEKFile string `yaml:"previous_kek_file"`
	PreviousKEKPath string `yaml:"-"`
	// TraceContentRetentionDays bounds how long captured (redacted, encrypted)
	// gateway trace bodies are kept. Zero means the default; the API purges
	// expired rows hourly.
	TraceContentRetentionDays int `yaml:"trace_content_retention_days"`
	// RequestLogRetentionDays bounds how long sealed raw request/response
	// records (gateway_request_logs) are kept. Zero means the default; the API
	// purges expired rows hourly in bounded batches.
	RequestLogRetentionDays int `yaml:"request_log_retention_days"`
	// AuditRetentionDays bounds how long gateway audit records (gateway_audit)
	// are kept. Zero means the default; the same hourly purge job removes
	// expired rows per organization.
	AuditRetentionDays int `yaml:"audit_retention_days"`
	// TraceRetentionDays bounds how long gateway trace metadata
	// (gateway_traces, partitioned by day) is kept. Whole expired daily
	// partitions are dropped; captured bodies keep their separate
	// trace_content_retention_days schedule.
	TraceRetentionDays int `yaml:"trace_retention_days"`
}

// PolicySigning points at the ed25519 key used to sign policy snapshots.
type PolicySigning struct {
	KeyFile string `yaml:"key_file"`
	KeyPath string `yaml:"-"`
}

// InstallerConfig controls the reusable install key.
type InstallerConfig struct {
	// SecretFile is the 32-byte AES key used to encrypt the displayable
	// install key. A missing file is created with 0600; the path must be on a
	// writable volume. Empty defaults to <config dir>/install-key-secret.
	SecretFile string `yaml:"secret_file"`
	SecretPath string `yaml:"-"`
	// ExternalGRPCTLS declares that Agents reach the gRPC endpoint through a
	// TLS-terminating load balancer or reverse proxy. The backend listener
	// stays plaintext behind that proxy; generated Agent install configs must
	// still enable client TLS.
	ExternalGRPCTLS bool `yaml:"external_grpc_tls"`
}

// AgentReleases points at the read-only directory holding release-index.yaml
// and signed agent artifacts, mounted by the deployment.
type AgentReleases struct {
	Dir string `yaml:"dir"`
	// PublicKeyFile is the PEM public key used by the one-command installer to
	// verify detached artifact signatures. Empty means SHA-256 only.
	PublicKeyFile string `yaml:"public_key_file"`
	// UploadsDir receives release bundles published from the console. Empty
	// means publishing writes into Dir, which requires a writable directory
	// (local development). Container deployments mount a separate volume.
	UploadsDir     string `yaml:"uploads_dir"`
	DirPath        string `yaml:"-"`
	PublicKeyPath  string `yaml:"-"`
	UploadsDirPath string `yaml:"-"`
}

// TLS optionally serves the HTTP listener over TLS with a server certificate.
// Local development defaults to plain HTTP; tokens are the only agent
// credential either way.
type TLS struct {
	Enabled  bool   `yaml:"enabled"`
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	// Resolved absolute paths, populated by Load.
	CertPath string `yaml:"-"`
	KeyPath  string `yaml:"-"`
}

// Database holds the PostgreSQL connection. Password is never stored in YAML;
// it is read at startup from a permission-restricted secret file referenced by
// PasswordFile.
type Database struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	Name         string `yaml:"name"`
	User         string `yaml:"user"`
	PasswordFile string `yaml:"password_file"`
	SSLMode      string `yaml:"ssl_mode"`
	// Password is populated by Load from PasswordFile; never decoded from YAML.
	Password string `yaml:"-"`
}

// Session controls web session lifetime and idle timeout.
type Session struct {
	IdleTimeout     Duration `yaml:"idle_timeout"`
	AbsoluteTimeout Duration `yaml:"absolute_timeout"`
	// CookiesSecure marks session cookies Secure. Set true when browsers reach
	// the console over HTTPS (through NGINX); false only for plain-HTTP local dev.
	CookiesSecure bool `yaml:"cookies_secure"`
}

// Auth controls login rate limiting and lockout.
type Auth struct {
	LoginMaxFailures   int      `yaml:"login_max_failures"`
	LoginFailureWindow Duration `yaml:"login_failure_window"`
	LoginLockDuration  Duration `yaml:"login_lock_duration"`
}

// Enrollment controls one-time enrollment token lifetime.
type Enrollment struct {
	TokenTTL Duration `yaml:"token_ttl"`
}

// Assets controls Skill content upload limits.
type Assets struct {
	SkillUploadMaxBytes int64 `yaml:"skill_upload_max_bytes"`
}

// Agent controls Agent 控制流的时限与离线判定。省略时使用内置默认值，
// 显式提供时按范围校验。
type Agent struct {
	// OfflineAfterSeconds 是连续无心跳后把端点从 online 置为 offline 的秒数。
	OfflineAfterSeconds int `yaml:"offline_after_seconds"`
	// SweepSeconds 是离线巡检的执行周期（秒）。
	SweepSeconds int `yaml:"sweep_seconds"`
	// CommandTTL 是下发给 Agent 的控制命令（Kill Switch/卸载/恢复）有效期。
	CommandTTL Duration `yaml:"command_ttl"`
	// UpgradeOfferTTL 是升级 offer 的有效期，Agent 必须在期限内完成下载与应用。
	UpgradeOfferTTL Duration `yaml:"upgrade_offer_ttl"`
}

// Agent 配置默认值：心跳周期 30s、连续 90s 无心跳判离线、命令 1h、
// 升级 offer 24h。
const (
	defaultAgentOfflineAfterSeconds = 90
	defaultAgentSweepSeconds        = 30
	defaultAgentCommandTTL          = time.Hour
	defaultAgentUpgradeOfferTTL     = 24 * time.Hour
	minAgentOfflineAfterSeconds     = 30
	maxAgentOfflineAfterSeconds     = 3600
	maxAgentSweepSeconds            = 3600
)

// Gateway 保留期默认值与范围。捕获正文默认 7 天；请求记录与正文共用
// 7 天口径；审计与 trace 元数据默认 90 天。
const (
	defaultGatewayTraceContentRetentionDays = 7
	minGatewayTraceContentRetentionDays     = 1
	maxGatewayTraceContentRetentionDays     = 365

	defaultGatewayRequestLogRetentionDays = 7
	minGatewayRequestLogRetentionDays     = 1
	maxGatewayRequestLogRetentionDays     = 365

	defaultGatewayAuditRetentionDays = 90
	minGatewayAuditRetentionDays     = 1
	maxGatewayAuditRetentionDays     = 3650

	defaultGatewayTraceRetentionDays = 90
	minGatewayTraceRetentionDays     = 1
	maxGatewayTraceRetentionDays     = 3650
)

// OfflineAfter 返回离线判定阈值。
func (a Agent) OfflineAfter() time.Duration {
	return time.Duration(a.OfflineAfterSeconds) * time.Second
}

// SweepInterval 返回离线巡检周期。
func (a Agent) SweepInterval() time.Duration {
	return time.Duration(a.SweepSeconds) * time.Second
}

// applyDefaults 填充未显式提供的 Agent 时限配置（零值视为未提供）。
// 显式给出的负值或越界值仍会在 validate 中被拒绝。
func (c *Config) applyDefaults() {
	if c.Agent.OfflineAfterSeconds == 0 {
		c.Agent.OfflineAfterSeconds = defaultAgentOfflineAfterSeconds
	}
	if c.Agent.SweepSeconds == 0 {
		c.Agent.SweepSeconds = defaultAgentSweepSeconds
	}
	if c.Agent.CommandTTL.D() == 0 {
		c.Agent.CommandTTL = Duration(defaultAgentCommandTTL)
	}
	if c.Agent.UpgradeOfferTTL.D() == 0 {
		c.Agent.UpgradeOfferTTL = Duration(defaultAgentUpgradeOfferTTL)
	}
	if c.RuntimeJudgment.DataPolicy == "" {
		c.RuntimeJudgment.DataPolicy = "metadata_only"
	}
	if c.RuntimeJudgment.MaxEvents == 0 {
		c.RuntimeJudgment.MaxEvents = 40
	}
	if c.RuntimeJudgment.MaxInputTokens == 0 {
		c.RuntimeJudgment.MaxInputTokens = 8000
	}
	if c.RuntimeJudgment.IntervalSeconds == 0 {
		c.RuntimeJudgment.IntervalSeconds = 5
	}
	if c.RuntimeJudgment.SessionMemory.RecentWindowEvents == 0 {
		c.RuntimeJudgment.SessionMemory.RecentWindowEvents = 20
	}
	if c.RuntimeJudgment.SessionMemory.RelevanceLimit == 0 {
		c.RuntimeJudgment.SessionMemory.RelevanceLimit = 20
	}
	if c.RuntimeJudgment.SessionMemory.MaxInputTokens == 0 {
		c.RuntimeJudgment.SessionMemory.MaxInputTokens = 12000
	}
	if c.RuntimeJudgment.SessionMemory.Summary.SegmentEvents == 0 {
		c.RuntimeJudgment.SessionMemory.Summary.SegmentEvents = 50
	}
	if c.RuntimeJudgment.SessionMemory.Summary.SegmentBytes == 0 {
		c.RuntimeJudgment.SessionMemory.Summary.SegmentBytes = 65536
	}
	if c.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession == 0 {
		c.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession = 40
	}
	if c.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens == 0 {
		c.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens = 12000
	}
	if c.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds == 0 {
		c.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds = 1800
	}
	if c.Gateway.TraceContentRetentionDays == 0 {
		c.Gateway.TraceContentRetentionDays = defaultGatewayTraceContentRetentionDays
	}
	if c.Gateway.RequestLogRetentionDays == 0 {
		c.Gateway.RequestLogRetentionDays = defaultGatewayRequestLogRetentionDays
	}
	if c.Gateway.AuditRetentionDays == 0 {
		c.Gateway.AuditRetentionDays = defaultGatewayAuditRetentionDays
	}
	if c.Gateway.TraceRetentionDays == 0 {
		c.Gateway.TraceRetentionDays = defaultGatewayTraceRetentionDays
	}
	c.applyAssessmentAutoDefaults()
	c.applyAgentRolloutDefaults()
}

// Load reads and strictly validates the YAML config at path, then loads the
// database password from the referenced secret file (resolved relative to the
// config file's directory).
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

	cfg.applyDefaults()
	if err := cfg.validate(path); err != nil {
		return Config{}, err
	}

	secretPath := cfg.Database.PasswordFile
	if !filepath.IsAbs(secretPath) {
		secretPath = filepath.Join(filepath.Dir(path), secretPath)
	}
	password, err := readSecret(secretPath)
	if err != nil {
		return Config{}, fmt.Errorf("读取数据库密码 Secret 文件: %w", err)
	}
	cfg.Database.Password = password

	resolveTLSPaths(path, &cfg.TLS)
	resolveTLSPaths(path, &cfg.GRPCTLS)

	if cfg.PolicySigning.KeyFile == "" {
		return Config{}, fmt.Errorf("配置文件 %q 缺少 policy_signing.key_file", path)
	}
	policyKey := cfg.PolicySigning.KeyFile
	if !filepath.IsAbs(policyKey) {
		policyKey = filepath.Join(filepath.Dir(path), policyKey)
	}
	cfg.PolicySigning.KeyPath = filepath.Clean(policyKey)
	if cfg.Gateway.TokenFile != "" {
		tokenPath := cfg.Gateway.TokenFile
		if !filepath.IsAbs(tokenPath) {
			tokenPath = filepath.Join(filepath.Dir(path), tokenPath)
		}
		cfg.Gateway.TokenPath = filepath.Clean(tokenPath)
	}
	base := filepath.Dir(path)
	bundleToken, err := resolveScopedToken(base, "bundle_token_file", cfg.Gateway.BundleTokenFile)
	if err != nil {
		return Config{}, err
	}
	cfg.Gateway.BundleTokenPath = bundleToken
	credentialToken, err := resolveScopedToken(base, "credential_token_file", cfg.Gateway.CredentialTokenFile)
	if err != nil {
		return Config{}, err
	}
	cfg.Gateway.CredentialTokenPath = credentialToken
	ingestToken, err := resolveScopedToken(base, "ingest_token_file", cfg.Gateway.IngestTokenFile)
	if err != nil {
		return Config{}, err
	}
	cfg.Gateway.IngestTokenPath = ingestToken
	if cfg.Gateway.KEKFile != "" {
		kekPath := cfg.Gateway.KEKFile
		if !filepath.IsAbs(kekPath) {
			kekPath = filepath.Join(filepath.Dir(path), kekPath)
		}
		cfg.Gateway.KEKPath = filepath.Clean(kekPath)
	}
	if cfg.Gateway.PreviousKEKFile != "" {
		cfg.Gateway.PreviousKEKPath = resolvePath(filepath.Dir(path), cfg.Gateway.PreviousKEKFile)
	}
	if cfg.AgentReleases.Dir != "" {
		relDir := cfg.AgentReleases.Dir
		if !filepath.IsAbs(relDir) {
			relDir = filepath.Join(filepath.Dir(path), relDir)
		}
		cfg.AgentReleases.DirPath = filepath.Clean(relDir)
	}
	if cfg.AgentReleases.UploadsDir != "" {
		upDir := cfg.AgentReleases.UploadsDir
		if !filepath.IsAbs(upDir) {
			upDir = filepath.Join(filepath.Dir(path), upDir)
		}
		cfg.AgentReleases.UploadsDirPath = filepath.Clean(upDir)
	}
	if cfg.AgentReleases.PublicKeyFile != "" {
		keyPath := resolvePath(filepath.Dir(path), cfg.AgentReleases.PublicKeyFile)
		if _, err := os.Stat(keyPath); err != nil {
			return Config{}, fmt.Errorf("读取 agent_releases.public_key_file: %w", err)
		}
		cfg.AgentReleases.PublicKeyPath = keyPath
	}
	if cfg.Installer.SecretFile != "" {
		secretPath := cfg.Installer.SecretFile
		if !filepath.IsAbs(secretPath) {
			secretPath = filepath.Join(filepath.Dir(path), secretPath)
		}
		cfg.Installer.SecretPath = filepath.Clean(secretPath)
	} else {
		cfg.Installer.SecretPath = filepath.Join(filepath.Dir(path), "install-key-secret")
	}
	if cfg.Audit.ExportDir != "" {
		cfg.Audit.ExportDirPath = filepath.Clean(cfg.Audit.ExportDir)
	}

	if cfg.Sandbox.Manager.URL != "" {
		base := filepath.Dir(path)
		cfg.Sandbox.Manager.CAFile = resolvePath(base, cfg.Sandbox.Manager.CAFile)
		cfg.Sandbox.Manager.CertFile = resolvePath(base, cfg.Sandbox.Manager.CertFile)
		cfg.Sandbox.Manager.KeyFile = resolvePath(base, cfg.Sandbox.Manager.KeyFile)
	}
	if err := cfg.loadModels(path); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// resolveTLSPaths makes certificate paths relative to the config file and
// stores the cleaned absolute paths used at startup.
func resolveTLSPaths(configPath string, t *TLS) {
	if !t.Enabled {
		return
	}
	base := filepath.Dir(configPath)
	t.CertPath = resolvePath(base, t.CertFile)
	t.KeyPath = resolvePath(base, t.KeyFile)
}

func resolvePath(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(base, p))
}

// resolveScopedToken resolves an optional gateway scoped token file and
// verifies it can be read and is non-empty at startup. An empty configured
// path means "not configured" and returns "" so the caller falls back to the
// main control token; a configured but missing/empty file is an error rather
// than a silent fallback.
func resolveScopedToken(base, field, path string) (string, error) {
	if path == "" {
		return "", nil
	}
	resolved := resolvePath(base, path)
	if _, err := readSecret(resolved); err != nil {
		return "", fmt.Errorf("读取 gateway.%s %s: %w", field, resolved, err)
	}
	return resolved, nil
}

func (c Config) validate(path string) error {
	for _, ip := range c.LocalUninstallTrustedTLSProxyIPs {
		if !ip.IsValid() || ip.Unmap().IsUnspecified() || ip.Unmap().IsMulticast() || ip.Zone() != "" {
			return errors.New("local_uninstall_trusted_tls_proxy_ips requires exact unicast addresses without zones")
		}
	}
	if c.HTTPAddr == "" {
		return fmt.Errorf("配置文件 %q 缺少必填项 http_addr", path)
	}
	_, port, err := net.SplitHostPort(c.HTTPAddr)
	if err != nil {
		return fmt.Errorf("配置文件 %q 的 http_addr 格式无效: %w", path, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("配置文件 %q 的 http_addr 端口必须在 1 到 65535 之间", path)
	}

	if c.Database.Host == "" || c.Database.Name == "" || c.Database.User == "" {
		return fmt.Errorf("配置文件 %q 的 database 缺少 host/name/user 必填项", path)
	}
	if c.Database.Port < 1 || c.Database.Port > 65535 {
		return fmt.Errorf("配置文件 %q 的 database.port 必须在 1 到 65535 之间", path)
	}
	if c.Database.PasswordFile == "" {
		return fmt.Errorf("配置文件 %q 的 database.password_file 为必填项", path)
	}
	if c.Database.SSLMode == "" {
		return fmt.Errorf("配置文件 %q 的 database.ssl_mode 为必填项", path)
	}

	if c.Session.IdleTimeout.D() <= 0 || c.Session.AbsoluteTimeout.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 session 时长必须为正数", path)
	}
	if c.Session.AbsoluteTimeout.D() < c.Session.IdleTimeout.D() {
		return fmt.Errorf("配置文件 %q 的 session.absolute_timeout 不能小于 idle_timeout", path)
	}

	if c.Auth.LoginMaxFailures <= 0 {
		return fmt.Errorf("配置文件 %q 的 auth.login_max_failures 必须为正数", path)
	}
	if c.Auth.LoginFailureWindow.D() <= 0 || c.Auth.LoginLockDuration.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 auth 时长必须为正数", path)
	}
	if c.Enrollment.TokenTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 enrollment.token_ttl 必须为正数", path)
	}
	if c.Enrollment.TokenTTL.D() > 24*time.Hour {
		return fmt.Errorf("配置文件 %q 的 enrollment.token_ttl 不能超过 24h", path)
	}
	if c.Assets.SkillUploadMaxBytes <= 0 {
		return fmt.Errorf("配置文件 %q 的 assets.skill_upload_max_bytes 必须为正数", path)
	}
	if c.Agent.OfflineAfterSeconds < minAgentOfflineAfterSeconds || c.Agent.OfflineAfterSeconds > maxAgentOfflineAfterSeconds {
		return fmt.Errorf("配置文件 %q 的 agent.offline_after_seconds 必须在 %d 到 %d 之间",
			path, minAgentOfflineAfterSeconds, maxAgentOfflineAfterSeconds)
	}
	if c.Agent.SweepSeconds <= 0 || c.Agent.SweepSeconds > maxAgentSweepSeconds {
		return fmt.Errorf("配置文件 %q 的 agent.sweep_seconds 必须在 1 到 %d 之间", path, maxAgentSweepSeconds)
	}
	if c.Agent.CommandTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 agent.command_ttl 必须为正数", path)
	}
	if c.Agent.UpgradeOfferTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 agent.upgrade_offer_ttl 必须为正数", path)
	}
	if err := validateHostPort(c.GRPCAddr, "grpc_addr", path); err != nil {
		return err
	}
	if c.HTTPAddr == c.GRPCAddr {
		return fmt.Errorf("配置文件 %q 的 http_addr/grpc_addr 不能重复", path)
	}
	if c.TLS.Enabled && (c.TLS.CertFile == "" || c.TLS.KeyFile == "") {
		return fmt.Errorf("配置文件 %q 启用 tls 时必须提供 cert_file/key_file", path)
	}
	if c.GRPCTLS.Enabled && (c.GRPCTLS.CertFile == "" || c.GRPCTLS.KeyFile == "") {
		return fmt.Errorf("配置文件 %q 启用 grpc_tls 时必须提供 cert_file/key_file", path)
	}
	if c.Gateway.TraceContentRetentionDays < minGatewayTraceContentRetentionDays ||
		c.Gateway.TraceContentRetentionDays > maxGatewayTraceContentRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.trace_content_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayTraceContentRetentionDays, maxGatewayTraceContentRetentionDays)
	}
	if c.Gateway.RequestLogRetentionDays < minGatewayRequestLogRetentionDays ||
		c.Gateway.RequestLogRetentionDays > maxGatewayRequestLogRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.request_log_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayRequestLogRetentionDays, maxGatewayRequestLogRetentionDays)
	}
	if c.Gateway.AuditRetentionDays < minGatewayAuditRetentionDays ||
		c.Gateway.AuditRetentionDays > maxGatewayAuditRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.audit_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayAuditRetentionDays, maxGatewayAuditRetentionDays)
	}
	if c.Gateway.TraceRetentionDays < minGatewayTraceRetentionDays ||
		c.Gateway.TraceRetentionDays > maxGatewayTraceRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.trace_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayTraceRetentionDays, maxGatewayTraceRetentionDays)
	}
	if c.Audit.ExportDir != "" && !filepath.IsAbs(c.Audit.ExportDir) {
		return fmt.Errorf("配置文件 %q 的 audit.export_dir 必须是绝对路径", path)
	}
	if c.Audit.RetentionDays < 0 || c.Audit.RetentionDays > maxAuditRetentionDays {
		return fmt.Errorf("配置文件 %q 的 audit.retention_days 必须在 0 到 %d 之间（0 表示不清理）",
			path, maxAuditRetentionDays)
	}
	if c.RuntimeJudgment.Enabled {
		switch c.RuntimeJudgment.DataPolicy {
		case "metadata_only", "redacted_excerpt", "local_only":
		default:
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.data_policy 必须是 metadata_only、redacted_excerpt 或 local_only", path)
		}
		if c.RuntimeJudgment.MaxEvents < 1 || c.RuntimeJudgment.MaxEvents > 200 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.max_events 必须在 1 到 200 之间", path)
		}
		if c.RuntimeJudgment.MaxInputTokens < 1000 || c.RuntimeJudgment.MaxInputTokens > 32000 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.max_input_tokens 必须在 1000 到 32000 之间", path)
		}
		if c.RuntimeJudgment.IntervalSeconds < 1 || c.RuntimeJudgment.IntervalSeconds > 3600 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.interval_seconds 必须在 1 到 3600 之间", path)
		}
	}
	if c.RuntimeJudgment.SessionMemory.Enabled {
		if !c.RuntimeJudgment.Enabled {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.enabled 需要 runtime_judgment.enabled=true", path)
		}
		if c.RuntimeJudgment.SessionMemory.RecentWindowEvents < 1 || c.RuntimeJudgment.SessionMemory.RecentWindowEvents > 200 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.recent_window_events 必须在 1 到 200 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.RelevanceLimit < 1 || c.RuntimeJudgment.SessionMemory.RelevanceLimit > 100 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.relevance_limit 必须在 1 到 100 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.MaxInputTokens < 1000 || c.RuntimeJudgment.SessionMemory.MaxInputTokens > 32000 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.max_input_tokens 必须在 1000 到 32000 之间", path)
		}
	}
	if c.RuntimeJudgment.SessionMemory.Summary.Enabled {
		if !c.RuntimeJudgment.Enabled {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.enabled 需要 runtime_judgment.enabled=true", path)
		}
		if !c.RuntimeJudgment.SessionMemory.Enabled {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.enabled 需要 runtime_judgment.session_memory.enabled=true", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.SegmentEvents < 1 || c.RuntimeJudgment.SessionMemory.Summary.SegmentEvents > 200 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.segment_events 必须在 1 到 200 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.SegmentBytes < 4096 || c.RuntimeJudgment.SessionMemory.Summary.SegmentBytes > 262144 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.segment_bytes 必须在 4096 到 262144 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession < 1 || c.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession > 500 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.max_calls_per_session 必须在 1 到 500 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens < 1000 || c.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens > 32000 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.max_input_tokens 必须在 1000 到 32000 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds < 60 || c.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds > 86400 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.idle_timeout_seconds 必须在 60 到 86400 之间", path)
		}
	}
	if err := c.validateAssessmentAuto(); err != nil {
		return fmt.Errorf("配置文件 %q: %w", path, err)
	}
	if err := c.validateAgentRollout(); err != nil {
		return fmt.Errorf("配置文件 %q: %w", path, err)
	}
	return nil
}

func validateHostPort(addr, field, path string) error {
	if addr == "" {
		return fmt.Errorf("配置文件 %q 缺少必填项 %s", path, field)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return fmt.Errorf("配置文件 %q 的 %s 格式无效: %v", path, field, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("配置文件 %q 的 %s 端口必须在 1 到 65535 之间", path, field)
	}
	return nil
}

// readSecret reads a secret file, trimming surrounding whitespace and
// rejecting empty content.
func readSecret(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(content))
	if value == "" {
		return "", fmt.Errorf("Secret 文件 %q 内容为空", path)
	}
	return value, nil
}
