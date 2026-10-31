package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写入配置: %v", err)
	}
	return path
}

const minimalYAML = `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`

func TestLoadAppliesBoundedDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Runtime.HeartbeatSeconds != 30 {
		t.Fatalf("heartbeat 默认值 = %d，期望 30", cfg.Runtime.HeartbeatSeconds)
	}
	if cfg.Runtime.DiscoveryIntervalSeconds != 900 {
		t.Fatalf("discovery 默认值 = %d，期望 900", cfg.Runtime.DiscoveryIntervalSeconds)
	}
	if cfg.State.SpoolMaxBytes != 512<<20 {
		t.Fatalf("spool 默认值 = %d", cfg.State.SpoolMaxBytes)
	}
	if !filepath.IsAbs(cfg.State.IdentityDir) {
		t.Fatalf("相对路径未解析为绝对路径: %q", cfg.State.IdentityDir)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	body := minimalYAML + "unknown_section: true\n"
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("未知字段应被拒绝")
	}
}

func TestLoadRejectsPlaintextNonLoopbackEndpoint(t *testing.T) {
	body := `backend:
  endpoint: "http://control.example.com:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("非回环明文 endpoint 应被拒绝")
	}
}

func TestLoadAcceptsHTTPSNonLoopback(t *testing.T) {
	body := `backend:
  endpoint: "https://control.example.com"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	if _, err := Load(writeConfig(t, body)); err != nil {
		t.Fatalf("HTTPS endpoint 应被接受: %v", err)
	}
}

func TestLoadRejectsOutOfRangeValues(t *testing.T) {
	cases := map[string]string{
		"heartbeat": `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
runtime:
  heartbeat_seconds: 1
`,
		"discovery": `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
runtime:
  discovery_interval_seconds: 5
`,
		"spool": `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
  spool_max_bytes: 1024
`,
	}
	for name, body := range cases {
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 越界配置应被拒绝", name)
		}
	}
}

func TestLoadAllowsPlaintextOnlyWithExplicitOptIn(t *testing.T) {
	body := `backend:
  endpoint: "http://control.example.com:8080"
  grpc_addr: "127.0.0.1:9443"
  allow_plaintext: true
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	if _, err := Load(writeConfig(t, body)); err != nil {
		t.Fatalf("显式 allow_plaintext 时应接受明文 endpoint: %v", err)
	}
}

func TestLoadRejectsMultipleDocuments(t *testing.T) {
	body := minimalYAML + "---\nbackend:\n  endpoint: \"http://127.0.0.1:8080\"\n"
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("多文档配置应被拒绝")
	}
}

func TestGRPCTLSResolvesCAFile(t *testing.T) {
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
  grpc_tls:
    enabled: true
    ca_file: "ca.pem"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	path := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Backend.GRPCTLS.CAFile != ca {
		t.Fatalf("ca_file = %q，期望 %q", cfg.Backend.GRPCTLS.CAFile, ca)
	}
}

func TestCursorIntegrationDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cursor := cfg.Integrations.Cursor
	if !cursor.IsEnabled() {
		t.Fatal("integrations.cursor.enabled 默认应为 true")
	}
	if cursor.Scope != "both" {
		t.Fatalf("scope 默认 = %q，期望 both", cursor.Scope)
	}
	if cursor.TimeoutSeconds() != 10 {
		t.Fatalf("hook_timeout_seconds 默认 = %d，期望 10", cursor.TimeoutSeconds())
	}
	if !cursor.AllowUpdatedInput() {
		t.Fatal("redact_allow_updated_input 默认应为 true")
	}
}

func TestCursorIntegrationResolvesProjectRoots(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.yaml")
	body := minimalYAML + `integrations:
  cursor:
    scope: project
    project_roots: ["../workspace"]
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := filepath.Join(dir, "..", "workspace")
	if len(cfg.Integrations.Cursor.ProjectRoots) != 1 || cfg.Integrations.Cursor.ProjectRoots[0] != want {
		t.Fatalf("project_roots = %v，期望 %q", cfg.Integrations.Cursor.ProjectRoots, want)
	}
	if got := cfg.CursorProjectRoots(); len(got) != 1 || got[0] != want {
		t.Fatalf("CursorProjectRoots = %v", got)
	}
}

func TestCursorIntegrationRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"scope":            "integrations:\n  cursor:\n    scope: global\n",
		"timeout":          "integrations:\n  cursor:\n    hook_timeout_seconds: 121\n",
		"timeout-negative": "integrations:\n  cursor:\n    hook_timeout_seconds: -1\n",
		"timeout-zero":     "integrations:\n  cursor:\n    hook_timeout_seconds: 0\n",
	}
	for name, extra := range cases {
		if _, err := Load(writeConfig(t, minimalYAML+extra)); err == nil {
			t.Fatalf("%s 非法配置应被拒绝", name)
		}
	}
}
