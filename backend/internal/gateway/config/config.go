// Package config loads and validates the gateway YAML configuration.
package config

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Duration is a YAML-friendly time.Duration ("3s", "500ms").
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return fmt.Errorf("duration must be a string: %w", err)
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) Std() time.Duration { return time.Duration(d) }

type TLS struct {
	CertFile string `yaml:"certFile"`
	KeyFile  string `yaml:"keyFile"`
}

type Listen struct {
	Address string `yaml:"address"`
	TLS     TLS    `yaml:"tls"`
}

type ControlPlane struct {
	BaseURL             string   `yaml:"baseURL"`
	TokenFile           string   `yaml:"tokenFile"`
	BundlePublicKeyFile string   `yaml:"bundlePublicKeyFile"`
	LKGFile             string   `yaml:"lkgFile"`
	PollInterval        Duration `yaml:"pollInterval"`
	MaxStaleness        Duration `yaml:"maxStaleness"`
	// Optional scoped service tokens. Empty fields fall back to TokenFile, so a
	// deployment with one shared token keeps working unchanged. A configured
	// file that is missing or empty fails startup instead of falling back.
	BundleTokenFile     string `yaml:"bundleTokenFile"`
	CredentialTokenFile string `yaml:"credentialTokenFile"`
	IngestTokenFile     string `yaml:"ingestTokenFile"`
	// AllowUnsignedLKG temporarily accepts a last-known-good bundle written by
	// a gateway version that predates LKG signing. Default false: unsigned LKG
	// files are rejected once the control plane is reachable again.
	AllowUnsignedLKG bool `yaml:"allowUnsignedLKG"`
}

// BundleTokenFileOrDefault returns the token file used to fetch signed bundles.
func (c ControlPlane) BundleTokenFileOrDefault() string {
	return c.tokenFileOrDefault(c.BundleTokenFile)
}

// CredentialTokenFileOrDefault returns the token file used to fetch provider
// credentials from the control plane.
func (c ControlPlane) CredentialTokenFileOrDefault() string {
	return c.tokenFileOrDefault(c.CredentialTokenFile)
}

// IngestTokenFileOrDefault returns the token file used to ship audit events,
// trace metadata, DLP findings and captured request bodies to the Backend.
func (c ControlPlane) IngestTokenFileOrDefault() string {
	return c.tokenFileOrDefault(c.IngestTokenFile)
}

func (c ControlPlane) tokenFileOrDefault(scoped string) string {
	if scoped != "" {
		return scoped
	}
	return c.TokenFile
}

type Secrets struct {
	KEKFile     string `yaml:"kekFile"`
	KeyHMACFile string `yaml:"keyHMACFile"`
}

type Limits struct {
	MaxRequestBodyBytes    int64 `yaml:"maxRequestBodyBytes"`
	MaxInspectBodyBytes    int64 `yaml:"maxInspectBodyBytes"`
	MaxResponseBufferBytes int64 `yaml:"maxResponseBufferBytes"`
	MaxStrictBufferBytes   int64 `yaml:"maxStrictBufferBytes"`
	MaxConcurrentStrict    int   `yaml:"maxConcurrentStrict"`
	MaxSSEEventBytes       int   `yaml:"maxSSEEventBytes"`
	MaxConcurrentRequests  int   `yaml:"maxConcurrentRequests"`
	// ServerReadTimeout bounds reading one request (header already has its own
	// shorter deadline); ServerIdleTimeout bounds keep-alive idle time. Neither
	// bounds response writing: SSE streams must not be cut off.
	ServerReadTimeout Duration `yaml:"serverReadTimeout"`
	ServerIdleTimeout Duration `yaml:"serverIdleTimeout"`
	// DefaultKeyRPM/TPM enable per-key quotas; 0 disables enforcement.
	DefaultKeyRPM int `yaml:"defaultKeyRpm"`
	DefaultKeyTPM int `yaml:"defaultKeyTpm"`
}

type Timeouts struct {
	UpstreamDial           Duration `yaml:"upstreamDial"`
	UpstreamTLSHandshake   Duration `yaml:"upstreamTLSHandshake"`
	UpstreamResponseHeader Duration `yaml:"upstreamResponseHeader"`
	UpstreamIdle           Duration `yaml:"upstreamIdle"`
	Inspection             Duration `yaml:"inspection"`
}

type FailureMode struct {
	Request  string `yaml:"request"`
	Response string `yaml:"response"`
}

type Audit struct {
	QueueSize     int      `yaml:"queueSize"`
	BatchSize     int      `yaml:"batchSize"`
	FlushInterval Duration `yaml:"flushInterval"`
	// Ingest ships audit events to the Backend so the console request log
	// reflects real traffic.
	Ingest bool `yaml:"ingest"`
	// CaptureBodies records the raw request/response of every proxied request
	// (encrypted at rest by the Backend, access audited).
	CaptureBodies bool `yaml:"captureBodies"`
	// MaxCaptureBytes bounds each captured body (both directions).
	MaxCaptureBytes int64 `yaml:"maxCaptureBytes"`
	// MaxCaptureRequestBytes / MaxCaptureResponseBytes bound each direction
	// independently. 0 inherits MaxCaptureBytes.
	MaxCaptureRequestBytes  int64 `yaml:"maxCaptureRequestBytes"`
	MaxCaptureResponseBytes int64 `yaml:"maxCaptureResponseBytes"`
}

// MaxCaptureLimitBytes is the largest accepted per-direction capture limit.
const MaxCaptureLimitBytes int64 = 16 << 20

// RequestCaptureLimit returns the effective request-direction capture limit.
func (a Audit) RequestCaptureLimit() int64 {
	if a.MaxCaptureRequestBytes > 0 {
		return a.MaxCaptureRequestBytes
	}
	return a.MaxCaptureBytes
}

// ResponseCaptureLimit returns the effective response-direction capture limit.
func (a Audit) ResponseCaptureLimit() int64 {
	if a.MaxCaptureResponseBytes > 0 {
		return a.MaxCaptureResponseBytes
	}
	return a.MaxCaptureBytes
}

type Trace struct {
	ContentRetentionDays int `yaml:"contentRetentionDays"`
	// CaptureEnabled is the master switch for storing redacted request/response
	// bodies. When false, traces carry metadata only regardless of
	// CaptureSample. Default false: body capture must be opted into.
	CaptureEnabled      bool         `yaml:"captureEnabled"`
	CaptureSample       string       `yaml:"captureSample"`
	RollupRetentionDays int          `yaml:"rollupRetentionDays"`
	Storage             TraceStorage `yaml:"storage"`
}

// TraceStorage enables shipping traces and DLP findings to the Backend ingest
// API. The data plane never connects to PostgreSQL itself. Disabled by default:
// records then stay in process memory only.
type TraceStorage struct {
	Enabled   bool `yaml:"enabled"`
	QueueSize int  `yaml:"queueSize"`
}

type Config struct {
	Listen       Listen       `yaml:"listen"`
	ControlPlane ControlPlane `yaml:"controlPlane"`
	Secrets      Secrets      `yaml:"secrets"`
	Limits       Limits       `yaml:"limits"`
	Timeouts     Timeouts     `yaml:"timeouts"`
	FailureMode  FailureMode  `yaml:"failureMode"`
	Audit        Audit        `yaml:"audit"`
	Trace        Trace        `yaml:"trace"`
}

// Load reads a strict YAML config file. Unknown fields and invalid values fail.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("读取配置 %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("解析配置: %w", err)
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c *Config) applyDefaults() {
	if c.ControlPlane.PollInterval == 0 {
		c.ControlPlane.PollInterval = Duration(15 * time.Second)
	}
	if c.ControlPlane.MaxStaleness == 0 {
		c.ControlPlane.MaxStaleness = Duration(10 * time.Minute)
	}
	// Fail closed by default: an expired or missing bundle rejects traffic
	// instead of proxying it with unknown policy.
	if c.FailureMode.Request == "" {
		c.FailureMode.Request = "closed"
	}
	if c.FailureMode.Response == "" {
		c.FailureMode.Response = "closed"
	}
	if c.Limits.MaxRequestBodyBytes == 0 {
		c.Limits.MaxRequestBodyBytes = 32 << 20
	}
	if c.Limits.MaxInspectBodyBytes == 0 {
		c.Limits.MaxInspectBodyBytes = 2 << 20
	}
	if c.Limits.MaxResponseBufferBytes == 0 {
		c.Limits.MaxResponseBufferBytes = 4 << 20
	}
	if c.Limits.MaxStrictBufferBytes == 0 {
		c.Limits.MaxStrictBufferBytes = 8 << 20
	}
	if c.Limits.MaxConcurrentStrict == 0 {
		c.Limits.MaxConcurrentStrict = 32
	}
	if c.Limits.MaxSSEEventBytes == 0 {
		c.Limits.MaxSSEEventBytes = 1 << 20
	}
	if c.Limits.MaxConcurrentRequests == 0 {
		c.Limits.MaxConcurrentRequests = 2000
	}
	if c.Limits.ServerReadTimeout == 0 {
		c.Limits.ServerReadTimeout = Duration(30 * time.Second)
	}
	if c.Limits.ServerIdleTimeout == 0 {
		c.Limits.ServerIdleTimeout = Duration(120 * time.Second)
	}
	if c.Timeouts.UpstreamDial == 0 {
		c.Timeouts.UpstreamDial = Duration(3 * time.Second)
	}
	if c.Timeouts.UpstreamTLSHandshake == 0 {
		c.Timeouts.UpstreamTLSHandshake = Duration(5 * time.Second)
	}
	if c.Timeouts.UpstreamResponseHeader == 0 {
		c.Timeouts.UpstreamResponseHeader = Duration(120 * time.Second)
	}
	if c.Timeouts.UpstreamIdle == 0 {
		c.Timeouts.UpstreamIdle = Duration(120 * time.Second)
	}
	if c.Timeouts.Inspection == 0 {
		c.Timeouts.Inspection = Duration(80 * time.Millisecond)
	}
	if c.Audit.QueueSize == 0 {
		c.Audit.QueueSize = 10000
	}
	if c.Audit.BatchSize == 0 {
		c.Audit.BatchSize = 500
	}
	if c.Audit.FlushInterval == 0 {
		c.Audit.FlushInterval = Duration(2 * time.Second)
	}
	if c.Audit.MaxCaptureBytes == 0 {
		c.Audit.MaxCaptureBytes = 1 << 20
	}
	if c.Trace.ContentRetentionDays == 0 {
		c.Trace.ContentRetentionDays = 7
	}
	if c.Trace.RollupRetentionDays == 0 {
		c.Trace.RollupRetentionDays = 90
	}
	if c.Trace.CaptureSample == "" {
		c.Trace.CaptureSample = "20%"
	}
	if c.Trace.Storage.QueueSize == 0 {
		c.Trace.Storage.QueueSize = 10000
	}
}

var validCaptureSamples = map[string]bool{
	"10%": true, "20%": true, "50%": true, "100%": true, "high_risk_only": true,
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.Listen.Address) == "" {
		return errors.New("listen.address 必填")
	}
	if c.ControlPlane.BaseURL == "" {
		return errors.New("controlPlane.baseURL 必填")
	}
	if c.ControlPlane.TokenFile == "" {
		return errors.New("controlPlane.tokenFile 必填")
	}
	if c.ControlPlane.BundlePublicKeyFile == "" {
		return errors.New("controlPlane.bundlePublicKeyFile 必填")
	}
	// Virtual-key verification is mandatory: without the HMAC secret the data
	// plane cannot authenticate any virtual key, so refuse to start instead of
	// silently injecting provider credentials for unauthenticated traffic.
	if strings.TrimSpace(c.Secrets.KeyHMACFile) == "" {
		return errors.New("secrets.keyHMACFile 必填（需与 Backend policy_signing.key_file 为同一份密钥材料）")
	}
	if c.Limits.MaxInspectBodyBytes > c.Limits.MaxRequestBodyBytes {
		return errors.New("maxInspectBodyBytes 不能大于 maxRequestBodyBytes")
	}
	if c.Audit.MaxCaptureBytes < 0 || c.Audit.MaxCaptureBytes > MaxCaptureLimitBytes {
		return fmt.Errorf("audit.maxCaptureBytes 必须在 0 到 %d 之间", MaxCaptureLimitBytes)
	}
	if c.Audit.MaxCaptureRequestBytes < 0 || c.Audit.MaxCaptureRequestBytes > MaxCaptureLimitBytes {
		return fmt.Errorf("audit.maxCaptureRequestBytes 必须在 0 到 %d 之间（0 表示继承 maxCaptureBytes）", MaxCaptureLimitBytes)
	}
	if c.Audit.MaxCaptureResponseBytes < 0 || c.Audit.MaxCaptureResponseBytes > MaxCaptureLimitBytes {
		return fmt.Errorf("audit.maxCaptureResponseBytes 必须在 0 到 %d 之间（0 表示继承 maxCaptureBytes）", MaxCaptureLimitBytes)
	}
	if c.Limits.DefaultKeyRPM < 0 || c.Limits.DefaultKeyTPM < 0 {
		return errors.New("defaultKeyRpm/defaultKeyTpm 不能为负数")
	}
	if c.Limits.MaxConcurrentRequests <= 0 {
		return errors.New("maxConcurrentRequests 必须大于 0")
	}
	if c.Limits.MaxConcurrentStrict <= 0 {
		return errors.New("maxConcurrentStrict 必须大于 0")
	}
	if c.Limits.MaxRequestBodyBytes <= 0 {
		return errors.New("maxRequestBodyBytes 必须大于 0")
	}
	if c.Limits.MaxResponseBufferBytes <= 0 {
		return errors.New("maxResponseBufferBytes 必须大于 0")
	}
	if c.Limits.MaxStrictBufferBytes <= 0 {
		return errors.New("maxStrictBufferBytes 必须大于 0")
	}
	if c.Limits.ServerReadTimeout <= 0 {
		return errors.New("serverReadTimeout 必须大于 0")
	}
	if c.Limits.ServerIdleTimeout <= 0 {
		return errors.New("serverIdleTimeout 必须大于 0")
	}
	for name, v := range map[string]string{"request": c.FailureMode.Request, "response": c.FailureMode.Response} {
		if v != "open" && v != "closed" {
			return fmt.Errorf("failureMode.%s 必须是 open 或 closed", name)
		}
	}
	if !validCaptureSamples[c.Trace.CaptureSample] {
		return fmt.Errorf("trace.captureSample 必须是 10%%、20%%、50%%、100%% 或 high_risk_only")
	}
	if c.Trace.ContentRetentionDays < 0 || c.Trace.RollupRetentionDays < 0 {
		return errors.New("trace retention 不能为负数")
	}
	if c.Trace.Storage.Enabled && c.Trace.Storage.QueueSize <= 0 {
		return errors.New("trace.storage.queueSize 必须大于 0")
	}
	return nil
}

// LoadKeyHMAC reads and validates the virtual-key HMAC secret at startup.
//
// The file must hold exactly the same bytes as the Backend's
// policy_signing.key_file: the Backend derives virtual-key entry hashes from
// that file, and the gateway verifies them with these bytes. When the file is
// a PEM ed25519 private key (the format the Backend generates), its public key
// must also equal bundlePub, proving that key HMAC and bundle signing share one
// key pair. Raw non-PEM secret files are accepted for compatibility but can only
// be checked for emptiness.
func LoadKeyHMAC(path string, bundlePub ed25519.PublicKey) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("读取 secrets.keyHMACFile %s: %w", path, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("secrets.keyHMACFile %s 是目录，不是密钥文件", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("secrets.keyHMACFile %s 权限 %04o 过于开放，要求 0600", path, info.Mode().Perm())
	}
	secret, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 secrets.keyHMACFile %s: %w", path, err)
	}
	if len(bytes.TrimSpace(secret)) == 0 {
		return nil, fmt.Errorf("secrets.keyHMACFile %s 为空", path)
	}
	if block, _ := pem.Decode(secret); block != nil {
		if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if ed, ok := key.(ed25519.PrivateKey); ok && len(bundlePub) == ed25519.PublicKeySize {
				if !ed.Public().(ed25519.PublicKey).Equal(bundlePub) {
					return nil, fmt.Errorf("secrets.keyHMACFile %s 与 controlPlane.bundlePublicKeyFile 不是同一把密钥", path)
				}
			}
		}
	}
	return secret, nil
}
