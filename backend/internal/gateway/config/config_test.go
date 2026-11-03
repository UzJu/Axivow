package config

import (
	"os"
	"path/filepath"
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
	if c.ControlPlane.PollInterval.Std() != 15*time.Second {
		t.Fatalf("poll interval = %s", c.ControlPlane.PollInterval.Std())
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
	withOrg := validYAML + `
trace:
  storage:
    organizationId: "00000000-0000-0000-0000-000000000000"
`
	if _, err := Load(writeTemp(t, withOrg)); err == nil || !strings.Contains(err.Error(), "dsnFile") {
		t.Fatalf("want dsnFile error, got %v", err)
	}
	withDSN := validYAML + `
trace:
  storage:
    dsnFile: /etc/axivow/secrets/gateway-dsn
`
	if _, err := Load(writeTemp(t, withDSN)); err == nil || !strings.Contains(err.Error(), "organizationId") {
		t.Fatalf("want organizationId error, got %v", err)
	}
	ok := validYAML + `
trace:
  storage:
    dsnFile: /etc/axivow/secrets/gateway-dsn
    organizationId: "00000000-0000-0000-0000-000000000000"
`
	c, err := Load(writeTemp(t, ok))
	if err != nil {
		t.Fatal(err)
	}
	if c.Trace.Storage.QueueSize != 10000 {
		t.Fatalf("queue size = %d", c.Trace.Storage.QueueSize)
	}
}
