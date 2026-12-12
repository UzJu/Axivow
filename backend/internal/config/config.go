package config

import (
	"fmt"
	"net/netip"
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
	// EconomyProfileID is used only when a session's rolling detection budget
	// is exhausted. Empty keeps the primary profile and stops at the hard cap.
	EconomyProfileID string `yaml:"economy_profile_id"`
	// IncrementalDisabled is the deployment rollback switch for stateful delta
	// passes. It does not change the rolling budget behavior.
	IncrementalDisabled bool `yaml:"incremental_disabled"`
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
