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

func TestIntegrationsCodexDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Integrations.Codex.IsEnabled() {
		t.Fatal("未配置 enabled 时应默认启用")
	}
	if cfg.Integrations.Codex.HookTimeoutSeconds != 10 {
		t.Fatalf("hook_timeout_seconds 默认值 = %d，期望 10", cfg.Integrations.Codex.HookTimeoutSeconds)
	}
	if cfg.Integrations.Codex.HookTimeoutShortSeconds != 3 {
		t.Fatalf("hook_timeout_short_seconds 默认值 = %d，期望 3", cfg.Integrations.Codex.HookTimeoutShortSeconds)
	}
}

func TestIntegrationsCodexExplicitValues(t *testing.T) {
	body := minimalYAML + `integrations:
  codex:
    enabled: false
    hook_timeout_seconds: 30
    hook_timeout_short_seconds: 2
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Integrations.Codex.IsEnabled() {
		t.Fatal("enabled=false 应被读取")
	}
	if cfg.Integrations.Codex.HookTimeoutSeconds != 30 || cfg.Integrations.Codex.HookTimeoutShortSeconds != 2 {
		t.Fatalf("超时值 = %+v", cfg.Integrations.Codex)
	}
}

func TestIntegrationsCodexRejectsOutOfRange(t *testing.T) {
	cases := map[string]string{
		"普通超时过大": "    hook_timeout_seconds: 121\n",
		"普通超时为负": "    hook_timeout_seconds: -1\n",
		"短超时过大":  "    hook_timeout_short_seconds: 4\n",
		"短超时为负":  "    hook_timeout_short_seconds: -1\n",
	}
	for name, line := range cases {
		body := minimalYAML + "integrations:\n  codex:\n" + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestClineIntegrationDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Integrations.Cline.IsEnabled() {
		t.Fatal("integrations.cline.enabled 缺省应为 true")
	}
	if cfg.Integrations.Cline.InstallScope != "global" {
		t.Fatalf("install_scope 默认值 = %q，期望 global", cfg.Integrations.Cline.InstallScope)
	}
	if cfg.Integrations.Cline.ManageHooksEnabled {
		t.Fatal("manage_hooks_enabled 缺省应为 false")
	}
}

func TestClineIntegrationValidation(t *testing.T) {
	cases := map[string]string{
		"非法 scope": `integrations:
  cline:
    install_scope: system
`,
		"workspace 缺少 roots": `integrations:
  cline:
    install_scope: workspace
`,
		"相对 roots": `integrations:
  cline:
    install_scope: workspace
    workspace_roots: ["relative/project"]
`,
		"空 root": `integrations:
  cline:
    workspace_roots: [""]
`,
	}
	for name, block := range cases {
		if _, err := Load(writeConfig(t, minimalYAML+block)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestClineIntegrationAcceptsWorkspaceScope(t *testing.T) {
	root := t.TempDir()
	body := minimalYAML + "integrations:\n  cline:\n    enabled: false\n    install_scope: workspace\n    workspace_roots: [\"" + root + "\"]\n    manage_hooks_enabled: true\n"
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cline := cfg.Integrations.Cline
	if cline.IsEnabled() {
		t.Fatal("enabled: false 应生效")
	}
	if cline.InstallScope != "workspace" || len(cline.WorkspaceRoots) != 1 || cline.WorkspaceRoots[0] != root {
		t.Fatalf("cline 配置 = %+v", cline)
	}
	if !cline.ManageHooksEnabled {
		t.Fatal("manage_hooks_enabled: true 应生效")
	}
}

func TestClineIntegrationRejectsUnknownField(t *testing.T) {
	body := minimalYAML + "integrations:\n  cline:\n    unknown_field: true\n"
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("integrations.cline 的未知字段应被拒绝")
	}
}
