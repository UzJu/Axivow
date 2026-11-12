package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const validYAML = `
listen:
  address: ":8443"
controlPlane:
  baseURL: "https://backend.internal"
  tokenFile: "/etc/axivow/secrets/control-token"
  bundlePublicKeyFile: "/etc/axivow/secrets/bundle.pub"
secrets:
  keyHMACFile: "/etc/axivow/secrets/policy-signing-key.pem"
failureMode:
  request: open
  response: open
`

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gateway.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadRejectsUnknownField(t *testing.T) {
	p := writeTemp(t, validYAML+"unknownKey: 1\n")
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "unknownKey") {
		t.Fatalf("want unknown field error, got %v", err)
	}
}

func TestLoadRejectsMissingAddress(t *testing.T) {
	p := writeTemp(t, `
controlPlane:
  baseURL: "https://backend.internal"
  tokenFile: "/tmp/token"
  bundlePublicKeyFile: "/tmp/pub"
`)
	if _, err := Load(p); err == nil {
		t.Fatal("want error for missing listen.address")
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	c, err := Load(writeTemp(t, validYAML))
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.MaxInspectBodyBytes != 2<<20 {
		t.Fatalf("inspect limit = %d", c.Limits.MaxInspectBodyBytes)
	}
	if c.Limits.MaxConcurrentStrict != 32 {
		t.Fatalf("strict concurrency = %d", c.Limits.MaxConcurrentStrict)
	}
	if c.Trace.CaptureSample != "20%" {
		t.Fatalf("capture sample = %s", c.Trace.CaptureSample)
	}
	if c.Trace.CaptureEnabled {
		t.Fatal("captureEnabled 默认必须为 false")
	}
	if c.ControlPlane.PollInterval.Std() != 15*time.Second {
		t.Fatalf("poll interval = %s", c.ControlPlane.PollInterval.Std())
	}
}

func TestLoadParsesCaptureEnabled(t *testing.T) {
	c, err := Load(writeTemp(t, validYAML+"trace:\n  captureEnabled: true\n  captureSample: \"50%\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Trace.CaptureEnabled || c.Trace.CaptureSample != "50%" {
		t.Fatalf("trace capture = %+v", c.Trace)
	}
}

func TestLoadParsesDurations(t *testing.T) {
	p := writeTemp(t, validYAML+"timeouts:\n  upstreamDial: 1500ms\n  inspection: 40ms\n")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Timeouts.UpstreamDial.Std() != 1500*time.Millisecond {
		t.Fatalf("dial = %s", c.Timeouts.UpstreamDial.Std())
	}
	if c.Timeouts.Inspection.Std() != 40*time.Millisecond {
		t.Fatalf("inspection = %s", c.Timeouts.Inspection.Std())
	}
}

func TestLoadRejectsInvalidCaptureSample(t *testing.T) {
	p := writeTemp(t, validYAML+"trace:\n  captureSample: \"30%\"\n")
	if _, err := Load(p); err == nil {
		t.Fatal("want invalid capture sample error")
	}
}

func TestLoadRejectsInvalidFailureMode(t *testing.T) {
	p := writeTemp(t, strings.Replace(validYAML, "request: open", "request: sometimes", 1))
	if _, err := Load(p); err == nil {
		t.Fatal("want invalid failureMode error")
	}
}

func TestLoadValidatesTraceStorage(t *testing.T) {
	ok := validYAML + `
trace:
  storage:
    enabled: true
`
	c, err := Load(writeTemp(t, ok))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Trace.Storage.Enabled || c.Trace.Storage.QueueSize != 10000 {
		t.Fatalf("storage = %+v", c.Trace.Storage)
	}
	bad := validYAML + `
trace:
  storage:
    enabled: true
    queueSize: -1
`
	if _, err := Load(writeTemp(t, bad)); err == nil {
		t.Fatal("want negative queueSize error")
	}
}

func TestLoadParsesCaptureDirectionLimits(t *testing.T) {
	c, err := Load(writeTemp(t, validYAML+`
audit:
  maxCaptureBytes: 4096
  maxCaptureRequestBytes: 1024
  maxCaptureResponseBytes: 2048
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Audit.MaxCaptureRequestBytes != 1024 || c.Audit.MaxCaptureResponseBytes != 2048 {
		t.Fatalf("capture limits = %+v", c.Audit)
	}
	if c.Audit.RequestCaptureLimit() != 1024 || c.Audit.ResponseCaptureLimit() != 2048 {
		t.Fatalf("effective limits = %d/%d", c.Audit.RequestCaptureLimit(), c.Audit.ResponseCaptureLimit())
	}
}

func TestLoadCaptureLimitsInheritMaxCaptureBytes(t *testing.T) {
	c, err := Load(writeTemp(t, validYAML+`
audit:
  maxCaptureBytes: 8192
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Audit.RequestCaptureLimit() != 8192 || c.Audit.ResponseCaptureLimit() != 8192 {
		t.Fatalf("inherited limits = %d/%d", c.Audit.RequestCaptureLimit(), c.Audit.ResponseCaptureLimit())
	}
}

func TestLoadRejectsInvalidCaptureLimits(t *testing.T) {
	cases := map[string]string{
		"maxCaptureBytes":         "  maxCaptureBytes: -1\n",
		"request_negative":        "  maxCaptureRequestBytes: -1\n",
		"response_negative":       "  maxCaptureResponseBytes: -1\n",
		"maxCaptureBytes_too_big": "  maxCaptureBytes: 16777217\n",
		"request_too_big":         "  maxCaptureRequestBytes: 16777217\n",
		"response_too_big":        "  maxCaptureResponseBytes: 16777217\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, validYAML+"audit:\n"+body)); err == nil {
				t.Fatal("want validation error")
			}
		})
	}
}

func TestLoadRejectsMissingKeyHMACFile(t *testing.T) {
	body := strings.Replace(validYAML, "secrets:\n  keyHMACFile: \"/etc/axivow/secrets/policy-signing-key.pem\"\n", "", 1)
	_, err := Load(writeTemp(t, body))
	if err == nil || !strings.Contains(err.Error(), "keyHMACFile") {
		t.Fatalf("want keyHMACFile error, got %v", err)
	}
}

func TestLoadDefaultsFailureModeClosed(t *testing.T) {
	body := strings.Replace(validYAML, "failureMode:\n  request: open\n  response: open\n", "", 1)
	c, err := Load(writeTemp(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if c.FailureMode.Request != "closed" || c.FailureMode.Response != "closed" {
		t.Fatalf("failureMode defaults = %+v, want closed/closed", c.FailureMode)
	}
}

func TestControlPlaneScopedTokenFallback(t *testing.T) {
	cp := ControlPlane{TokenFile: "/secrets/main-token"}
	if got := cp.BundleTokenFileOrDefault(); got != "/secrets/main-token" {
		t.Fatalf("bundle fallback = %q", got)
	}
	if got := cp.CredentialTokenFileOrDefault(); got != "/secrets/main-token" {
		t.Fatalf("credential fallback = %q", got)
	}
	if got := cp.IngestTokenFileOrDefault(); got != "/secrets/main-token" {
		t.Fatalf("ingest fallback = %q", got)
	}

	cp.BundleTokenFile = "/secrets/bundle-token"
	cp.CredentialTokenFile = "/secrets/credential-token"
	cp.IngestTokenFile = "/secrets/ingest-token"
	if got := cp.BundleTokenFileOrDefault(); got != "/secrets/bundle-token" {
		t.Fatalf("bundle scoped = %q", got)
	}
	if got := cp.CredentialTokenFileOrDefault(); got != "/secrets/credential-token" {
		t.Fatalf("credential scoped = %q", got)
	}
	if got := cp.IngestTokenFileOrDefault(); got != "/secrets/ingest-token" {
		t.Fatalf("ingest scoped = %q", got)
	}
}

func TestLoadParsesScopedTokenFiles(t *testing.T) {
	body := strings.Replace(validYAML,
		"  tokenFile: \"/etc/axivow/secrets/control-token\"\n",
		"  tokenFile: \"/etc/axivow/secrets/control-token\"\n"+
			"  bundleTokenFile: \"/etc/axivow/secrets/bundle-token\"\n"+
			"  credentialTokenFile: \"/etc/axivow/secrets/credential-token\"\n"+
			"  ingestTokenFile: \"/etc/axivow/secrets/ingest-token\"\n", 1)
	c, err := Load(writeTemp(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if c.ControlPlane.BundleTokenFile != "/etc/axivow/secrets/bundle-token" ||
		c.ControlPlane.CredentialTokenFile != "/etc/axivow/secrets/credential-token" ||
		c.ControlPlane.IngestTokenFile != "/etc/axivow/secrets/ingest-token" {
		t.Fatalf("scoped token fields = %+v", c.ControlPlane)
	}
	if got := c.ControlPlane.BundleTokenFileOrDefault(); got != "/etc/axivow/secrets/bundle-token" {
		t.Fatalf("bundle helper = %q", got)
	}
}

func TestLoadParsesAllowUnsignedLKG(t *testing.T) {
	body := strings.Replace(
		validYAML,
		"  bundlePublicKeyFile: \"/etc/axivow/secrets/bundle.pub\"\n",
		"  bundlePublicKeyFile: \"/etc/axivow/secrets/bundle.pub\"\n  allowUnsignedLKG: true\n", 1)
	c, err := Load(writeTemp(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if !c.ControlPlane.AllowUnsignedLKG {
		t.Fatal("allowUnsignedLKG not parsed")
	}
}

func writePEMKey(t *testing.T, dir string, perm os.FileMode) (string, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "policy-signing-key.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
	return path, pub
}

func TestLoadKeyHMAC(t *testing.T) {
	dir := t.TempDir()
	keyPath, pub := writePEMKey(t, dir, 0o600)
	secret, err := LoadKeyHMAC(keyPath, pub)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(secret) != string(raw) {
		t.Fatal("LoadKeyHMAC must return the raw file bytes (HMAC material)")
	}

	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyHMAC(keyPath, otherPub); err == nil || !strings.Contains(err.Error(), "不是同一把密钥") {
		t.Fatalf("want key mismatch error, got %v", err)
	}

	if _, err := LoadKeyHMAC(filepath.Join(dir, "missing.pem"), pub); err == nil {
		t.Fatal("want error for missing keyHMACFile")
	}

	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyHMAC(empty, pub); err == nil {
		t.Fatal("want error for empty keyHMACFile")
	}
}

func TestLoadKeyHMACRejectsOpenPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX permission bits")
	}
	dir := t.TempDir()
	keyPath, pub := writePEMKey(t, dir, 0o644)
	if _, err := LoadKeyHMAC(keyPath, pub); err == nil || !strings.Contains(err.Error(), "权限") {
		t.Fatalf("want permission error, got %v", err)
	}
}
