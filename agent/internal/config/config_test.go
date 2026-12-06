package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

// validConfig loads the minimal valid YAML so tests can mutate a fully
// defaulted Config and call Validate directly.
func validConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

const minimalYAML = `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`

func TestLoadResolvesRelativeStatePathsOnce(t *testing.T) {
	path := writeConfig(t, minimalYAML)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	base := filepath.Dir(path)
	for name, got := range map[string]string{
		"identity": cfg.IdentityDirPath(),
		"policy":   cfg.PolicyCachePath(),
		"events":   cfg.EventSpoolPath(),
	} {
		want := filepath.Join(base, map[string]string{
			"identity": "identity",
			"policy":   "policy.json",
			"events":   "events.jsonl",
		}[name])
		if got != want {
			t.Fatalf("%s = %q, want %q（相对路径只能解析一次）", name, got, want)
		}
	}
}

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
	if cfg.Integrations.Hermes.Enabled {
		t.Fatal("integrations.hermes.enabled 默认必须为 false（显式 opt-in）")
	}
	if cfg.Integrations.Hermes.HookTimeoutSeconds != 10 {
		t.Fatalf("hook_timeout_seconds 默认值 = %d，期望 10", cfg.Integrations.Hermes.HookTimeoutSeconds)
	}
	if cfg.Integrations.Hermes.FailClosed {
		t.Fatal("integrations.hermes.fail_closed 默认必须为 false")
	}
}

func TestEnsureIntervalDefaultsAndValidation(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Integrations.EnsureInterval(); got != 60 {
		t.Fatalf("ensure_interval_seconds 默认值 = %d，期望 60", got)
	}

	for _, value := range []string{"30", "1800"} {
		cfg, err := Load(writeConfig(t, minimalYAML+"integrations:\n  ensure_interval_seconds: "+value+"\n"))
		if err != nil {
			t.Fatalf("边界值 %s 应被接受: %v", value, err)
		}
		if got, want := cfg.Integrations.EnsureInterval(), value; strconv.Itoa(got) != want {
			t.Fatalf("ensure_interval_seconds = %d，期望 %s", got, want)
		}
	}

	// 显式 0 不是“使用默认值”的写法：省略键才是。越界值同样必须启动失败。
	for _, value := range []string{"0", "-1", "29", "1801"} {
		if _, err := Load(writeConfig(t, minimalYAML+"integrations:\n  ensure_interval_seconds: "+value+"\n")); err == nil {
			t.Fatalf("ensure_interval_seconds=%s 应被拒绝", value)
		}
	}
}

func TestDeepSeekHarnessDefaults(t *testing.T) {
	cfg := validConfig(t)
	dsh := cfg.Integrations.DeepSeekHarness
	if dsh.IsEnabled() {
		t.Fatal("deepseek_harness 必须显式 opt-in（默认关闭）")
	}
	if dsh.Profile != "web" {
		t.Fatalf("profile = %q, want web", dsh.Profile)
	}
	if dsh.HookTimeoutSeconds != 5 || dsh.MaxObserveInflight != 16 {
		t.Fatalf("budgets = %d/%d", dsh.HookTimeoutSeconds, dsh.MaxObserveInflight)
	}
}

func TestDeepSeekHarnessExplicitSettings(t *testing.T) {
	path := writeConfig(t, minimalYAML+`integrations:
  deepseek_harness:
    enabled: true
    profile: headless
    hook_timeout_seconds: 8
    fail_closed: true
    max_observe_inflight: 4
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	dsh := cfg.Integrations.DeepSeekHarness
	if !dsh.IsEnabled() || dsh.Profile != "headless" || !dsh.FailClosed {
		t.Fatalf("settings = %+v", dsh)
	}
	if dsh.HookTimeoutSeconds != 8 || dsh.MaxObserveInflight != 4 {
		t.Fatalf("budgets = %d/%d", dsh.HookTimeoutSeconds, dsh.MaxObserveInflight)
	}
}

func TestDeepSeekHarnessRejectsUnsafeSettings(t *testing.T) {
	cases := []string{
		`integrations:
  deepseek_harness:
    profile: "../etc"
`,
		`integrations:
  deepseek_harness:
    home: relative/path
`,
		`integrations:
  deepseek_harness:
    binary_path: relative/dsh
`,
		`integrations:
  deepseek_harness:
    hook_timeout_seconds: 60
`,
		`integrations:
  deepseek_harness:
    max_observe_inflight: 1000
`,
	}
	for _, body := range cases {
		if _, err := Load(writeConfig(t, minimalYAML+body)); err == nil {
			t.Fatalf("配置被接受：%s", body)
		}
	}
}

func TestLoadAcceptsHermesIntegrationSettings(t *testing.T) {
	body := minimalYAML + `integrations:
  hermes:
    enabled: true
    hook_timeout_seconds: 120
    fail_closed: true
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Integrations.Hermes.Enabled || !cfg.Integrations.Hermes.FailClosed {
		t.Fatalf("integrations.hermes = %+v", cfg.Integrations.Hermes)
	}
	if cfg.Integrations.Hermes.HookTimeoutSeconds != 120 {
		t.Fatalf("hook_timeout_seconds = %d", cfg.Integrations.Hermes.HookTimeoutSeconds)
	}
}

func TestLoadRejectsHermesTimeoutOutOfRange(t *testing.T) {
	for _, timeout := range []string{"-1", "121"} {
		body := minimalYAML + "integrations:\n  hermes:\n    hook_timeout_seconds: " + timeout + "\n"
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("hook_timeout_seconds=%s 应被拒绝", timeout)
		}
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

func TestIntegrationsCodexScope(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Integrations.Codex.Scope != "user" {
		t.Fatalf("scope 默认值 = %q，期望 user", cfg.Integrations.Codex.Scope)
	}

	body := minimalYAML + `integrations:
  codex:
    scope: system
`
	cfg, err = Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("scope=system 应被接受: %v", err)
	}
	if cfg.Integrations.Codex.Scope != "system" {
		t.Fatalf("scope = %q，期望 system", cfg.Integrations.Codex.Scope)
	}

	both := minimalYAML + `integrations:
  codex:
    scope: both
`
	if _, err := Load(writeConfig(t, both)); err == nil {
		t.Fatal("scope=both 必须被拒绝")
	} else if !strings.Contains(err.Error(), "执行两次") || !strings.Contains(err.Error(), "both") {
		t.Fatalf("scope=both 错误文案应说明重复执行，实际: %v", err)
	}

	invalid := minimalYAML + `integrations:
  codex:
    scope: project
`
	if _, err := Load(writeConfig(t, invalid)); err == nil {
		t.Fatal("未知 scope 必须被拒绝")
	} else if !strings.Contains(err.Error(), "user 或 system") {
		t.Fatalf("未知 scope 错误文案不明确: %v", err)
	}
}

func TestIntegrationsKilocodeDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	kilo := cfg.Integrations.Kilocode
	if !kilo.IsEnabled() {
		t.Fatal("未配置 enabled 时应默认启用")
	}
	if kilo.PluginDir != "" || kilo.BinaryPath != "" {
		t.Fatalf("plugin_dir/binary_path 默认应为空：%+v", kilo)
	}
	if kilo.HookTimeoutMS != 1500 {
		t.Fatalf("hook_timeout_ms 默认值 = %d，期望 1500", kilo.HookTimeoutMS)
	}
	if kilo.FallbackTimeoutMS != 3000 {
		t.Fatalf("fallback_timeout_ms 默认值 = %d，期望 3000", kilo.FallbackTimeoutMS)
	}
	if kilo.ObserveThrottleMS == nil || *kilo.ObserveThrottleMS != 1000 {
		t.Fatalf("observe_throttle_ms 默认值 = %v，期望 1000", kilo.ObserveThrottleMS)
	}
}

func TestWorkBuddyHookTimeoutValidation(t *testing.T) {
	cfg := validConfig(t)
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero must default to 10: %v", err)
	}
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 121
	if err := cfg.Validate(); err == nil {
		t.Fatal("121 must be rejected")
	}
}

func TestIntegrationsWorkBuddyDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Integrations.WorkBuddy.IsEnabled() {
		t.Fatal("未配置 enabled 时应默认启用")
	}
	if cfg.Integrations.WorkBuddy.HookTimeoutSeconds != 10 {
		t.Fatalf("hook_timeout_seconds 默认值 = %d，期望 10", cfg.Integrations.WorkBuddy.HookTimeoutSeconds)
	}
}

func TestIntegrationsKilocodeExplicitValues(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), "kilo-plugin")
	binaryPath := filepath.Join(t.TempDir(), "kilo")
	body := minimalYAML + `integrations:
  kilocode:
    enabled: false
    plugin_dir: ` + strconv.Quote(pluginDir) + `
    binary_path: ` + strconv.Quote(binaryPath) + `
    hook_timeout_ms: 250
    fallback_timeout_ms: 800
    observe_throttle_ms: 0
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	kilo := cfg.Integrations.Kilocode
	if kilo.IsEnabled() {
		t.Fatal("enabled=false 应被读取")
	}
	if kilo.PluginDir != pluginDir || kilo.BinaryPath != binaryPath {
		t.Fatalf("路径字段 = %+v", kilo)
	}
	if kilo.HookTimeoutMS != 250 || kilo.FallbackTimeoutMS != 800 {
		t.Fatalf("超时字段 = %+v", kilo)
	}
	if kilo.ObserveThrottleMS == nil || *kilo.ObserveThrottleMS != 0 {
		t.Fatalf("显式 observe_throttle_ms: 0 应被保留，得到 %v", kilo.ObserveThrottleMS)
	}
}

func TestIntegrationsWorkBuddyExplicitValues(t *testing.T) {
	body := minimalYAML + `integrations:
  workbuddy:
    enabled: false
    hook_timeout_seconds: 30
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Integrations.WorkBuddy.IsEnabled() {
		t.Fatal("enabled=false 应被读取")
	}
	if cfg.Integrations.WorkBuddy.HookTimeoutSeconds != 30 {
		t.Fatalf("hook_timeout_seconds = %d，期望 30", cfg.Integrations.WorkBuddy.HookTimeoutSeconds)
	}
}

func TestIntegrationsKilocodeAcceptsBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		hook     int
		fallback int
		throttle int
	}{
		{name: "下限", hook: 200, fallback: 500, throttle: 0},
		{name: "上限", hook: 5000, fallback: 10000, throttle: 60000},
	}
	for _, tc := range cases {
		body := minimalYAML + fmt.Sprintf(`integrations:
  kilocode:
    hook_timeout_ms: %d
    fallback_timeout_ms: %d
    observe_throttle_ms: %d
`, tc.hook, tc.fallback, tc.throttle)
		cfg, err := Load(writeConfig(t, body))
		if err != nil {
			t.Fatalf("%s 应被接受: %v", tc.name, err)
		}
		kilo := cfg.Integrations.Kilocode
		if kilo.HookTimeoutMS != tc.hook || kilo.FallbackTimeoutMS != tc.fallback {
			t.Fatalf("%s 超时值 = %+v", tc.name, kilo)
		}
		if kilo.ObserveThrottleMS == nil || *kilo.ObserveThrottleMS != tc.throttle {
			t.Fatalf("%s observe_throttle_ms = %v，期望 %d", tc.name, kilo.ObserveThrottleMS, tc.throttle)
		}
	}
}

func TestIntegrationsWorkBuddyAcceptsBoundaries(t *testing.T) {
	for _, value := range []int{1, 120} {
		body := minimalYAML + "integrations:\n  workbuddy:\n    hook_timeout_seconds: " + strconv.Itoa(value) + "\n"
		cfg, err := Load(writeConfig(t, body))
		if err != nil {
			t.Fatalf("hook_timeout_seconds=%d 应被接受: %v", value, err)
		}
		if cfg.Integrations.WorkBuddy.HookTimeoutSeconds != value {
			t.Fatalf("hook_timeout_seconds = %d，期望 %d", cfg.Integrations.WorkBuddy.HookTimeoutSeconds, value)
		}
	}
}

func TestIntegrationsKilocodeRejectsOutOfRange(t *testing.T) {
	cases := map[string]string{
		"同步超时过小":   "    hook_timeout_ms: 199\n",
		"同步超时过大":   "    hook_timeout_ms: 5001\n",
		"回退超时过小":   "    fallback_timeout_ms: 499\n",
		"回退超时过大":   "    fallback_timeout_ms: 10001\n",
		"节流过小":     "    observe_throttle_ms: -1\n",
		"节流过大":     "    observe_throttle_ms: 60001\n",
		"插件目录相对路径": "    plugin_dir: \"plugin\"\n",
		"二进制相对路径":  "    binary_path: \"bin/kilo\"\n",
		"未知字段":     "    unknown_field: true\n",
	}
	for name, line := range cases {
		body := minimalYAML + "integrations:\n  kilocode:\n" + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestIntegrationsWorkBuddyRejectsOutOfRange(t *testing.T) {
	cases := map[string]string{
		"超时过大": "    hook_timeout_seconds: 121\n",
		"超时为负": "    hook_timeout_seconds: -1\n",
	}
	for name, line := range cases {
		body := minimalYAML + "integrations:\n  workbuddy:\n" + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestIntegrationWorkBuddyRejectsUnknownField(t *testing.T) {
	body := minimalYAML + `integrations:
  workbuddy:
    hook_timeout_seconds: 10
    unknown_key: true
`
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("workbuddy 未知字段应被拒绝")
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
	body := minimalYAML + "integrations:\n  cline:\n    enabled: false\n    install_scope: workspace\n    workspace_roots: [" + strconv.Quote(root) + "]\n    manage_hooks_enabled: true\n"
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

func TestDefaultUserHomesGlobByPlatform(t *testing.T) {
	cases := map[string]string{
		"darwin":  "/Users/*",
		"linux":   "/home/*",
		"windows": `C:\Users\*`,
	}
	for goos, want := range cases {
		if got := DefaultUserHomesGlob(goos); got != want {
			t.Fatalf("%s: glob = %q，期望 %q", goos, got, want)
		}
	}
}

func TestEnumerateUserHomesDefaultsTrue(t *testing.T) {
	cfg := validConfig(t)
	if cfg.Discovery.EnumerateUserHomes == nil {
		t.Fatal("discovery.enumerate_user_homes 未写入默认值")
	}
	if !*cfg.Discovery.EnumerateUserHomes {
		t.Fatal("discovery.enumerate_user_homes 默认必须为 true")
	}
	if cfg.Discovery.UserHomesGlob != "" {
		t.Fatalf("user_homes_glob 默认必须为空以使用平台 glob，实际 %q", cfg.Discovery.UserHomesGlob)
	}
}

func TestEnumerateUserHomesExplicitFalse(t *testing.T) {
	body := minimalYAML + "discovery:\n  enumerate_user_homes: false\n"
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Discovery.EnumerateUserHomes == nil || *cfg.Discovery.EnumerateUserHomes {
		t.Fatalf("显式 enumerate_user_homes: false 必须保留，实际 %v", cfg.Discovery.EnumerateUserHomes)
	}
}

func TestRuntimeEgressDefaultsDisabled(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Runtime.Egress.Enabled {
		t.Fatal("runtime.egress.enabled 默认必须为 false")
	}
	if len(cfg.Runtime.Egress.Rules) != 0 {
		t.Fatalf("默认不应有规则: %+v", cfg.Runtime.Egress.Rules)
	}
}

func TestRuntimeEgressParsesRules(t *testing.T) {
	body := minimalYAML + `runtime:
  egress:
    enabled: true
    default_action: deny
    rules:
      - cidr: "203.0.113.0/24"
        port: 443
        protocol: tcp
        action: deny
        comment: "deny web"
      - cidr: "198.51.100.7"
        port: 0
        protocol: any
        action: allow
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := cfg.Runtime.Egress
	if !got.Enabled || got.DefaultAction != "deny" {
		t.Fatalf("egress 配置 = %+v", got)
	}
	if len(got.Rules) != 2 {
		t.Fatalf("规则数量 = %d", len(got.Rules))
	}
	if got.Rules[0].CIDR != "203.0.113.0/24" || got.Rules[0].Port != 443 ||
		got.Rules[0].Protocol != "tcp" || got.Rules[0].Action != "deny" ||
		got.Rules[0].Comment != "deny web" {
		t.Fatalf("规则 [0] = %+v", got.Rules[0])
	}
	spec := got.Spec()
	if spec.Enabled != got.Enabled || spec.DefaultAction != got.DefaultAction || len(spec.Rules) != len(got.Rules) {
		t.Fatalf("Spec() 转换不一致: %+v", spec)
	}
}

func TestRuntimeEgressRejectsUnknownField(t *testing.T) {
	body := minimalYAML + "runtime:\n  egress:\n    enabled: false\n    bogus: true\n"
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("runtime.egress 的未知字段应被拒绝")
	}
}

func TestRuntimeEgressRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"invalid cidr": `runtime:
  egress:
    enabled: true
    default_action: allow
    rules:
      - cidr: "10.0.0.0/33"
        port: 443
        protocol: tcp
        action: deny
`,
		"invalid port": `runtime:
  egress:
    enabled: true
    default_action: allow
    rules:
      - cidr: "10.0.0.0/8"
        port: 65536
        protocol: tcp
        action: deny
`,
		"invalid protocol": `runtime:
  egress:
    enabled: true
    default_action: allow
    rules:
      - cidr: "10.0.0.0/8"
        port: 443
        protocol: icmp
        action: deny
`,
		"invalid action": `runtime:
  egress:
    enabled: true
    default_action: allow
    rules:
      - cidr: "10.0.0.0/8"
        port: 443
        protocol: tcp
        action: block
`,
		"invalid default action": `runtime:
  egress:
    enabled: true
    default_action: block
`,
		"missing default action": `runtime:
  egress:
    enabled: true
`,
	}
	for name, block := range cases {
		if _, err := Load(writeConfig(t, minimalYAML+block)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestRuntimeEgressRejectsDomainAsUnsupported(t *testing.T) {
	body := minimalYAML + `runtime:
  egress:
    enabled: true
    default_action: allow
    rules:
      - cidr: "api.example.com"
        port: 443
        protocol: tcp
        action: deny
`
	_, err := Load(writeConfig(t, body))
	if err == nil || !strings.Contains(err.Error(), "不支持域名") {
		t.Fatalf("域名规则必须明确报 unsupported，实际: %v", err)
	}
}

func TestRuntimeEgressRejectsTooManyRules(t *testing.T) {
	var body strings.Builder
	body.WriteString(minimalYAML)
	body.WriteString("runtime:\n  egress:\n    enabled: true\n    default_action: allow\n    rules:\n")
	for i := 0; i < 257; i++ {
		body.WriteString("      - cidr: \"10.0.0.0/8\"\n        port: 1\n        protocol: tcp\n        action: deny\n")
	}
	_, err := Load(writeConfig(t, body.String()))
	if err == nil || !strings.Contains(err.Error(), "256") {
		t.Fatalf("超过 256 条规则必须被拒绝，实际: %v", err)
	}
}

func TestStateSpoolAndSessionDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	state := cfg.State
	if state.SpoolSyncMode != "batched" || state.SpoolSyncIntervalMS != 200 {
		t.Fatalf("spool sync 默认值 = %q/%d", state.SpoolSyncMode, state.SpoolSyncIntervalMS)
	}
	if state.SpoolSegmentBytes != 8<<20 {
		t.Fatalf("spool_segment_bytes 默认值 = %d", state.SpoolSegmentBytes)
	}
	if state.EventReadWindowBytes != 8<<20 {
		t.Fatalf("event_read_window_bytes 默认值 = %d", state.EventReadWindowBytes)
	}
	if state.SessionRecordTTLHours != 24 || state.SessionRecordMaxPerUser != 1024 {
		t.Fatalf("session record 默认值 = %d/%d", state.SessionRecordTTLHours, state.SessionRecordMaxPerUser)
	}
	if state.HealthFile != "" {
		t.Fatalf("health_file 默认值必须为空（由运行时推导），实际 %q", state.HealthFile)
	}
}

func TestStateSpoolSegmentDefaultsToHalfOfSmallQueue(t *testing.T) {
	body := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
  spool_max_bytes: 8388608
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.State.SpoolSegmentBytes != 4<<20 {
		t.Fatalf("小队列默认 segment = %d，期望 4 MiB", cfg.State.SpoolSegmentBytes)
	}
}

func TestStateSpoolSyncAcceptsEach(t *testing.T) {
	body := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
  spool_sync_mode: "each"
  spool_sync_interval_ms: 20
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.State.SpoolSyncMode != "each" || cfg.State.SpoolSyncIntervalMS != 20 {
		t.Fatalf("显式 sync 设置 = %q/%d", cfg.State.SpoolSyncMode, cfg.State.SpoolSyncIntervalMS)
	}
}

func TestStateSpoolRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"未知同步模式":         "  spool_sync_mode: \"never\"\n",
		"同步间隔过小":         "  spool_sync_interval_ms: 19\n",
		"同步间隔过大":         "  spool_sync_interval_ms: 5001\n",
		"segment 过大":     "  spool_segment_bytes: 67108865\n",
		"segment 超过容量一半": "  spool_max_bytes: 1048576\n  spool_segment_bytes: 1048576\n",
	}
	for name, line := range cases {
		body := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
` + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestStateCapacityRejectsOutOfRange(t *testing.T) {
	cases := map[string]string{
		"读窗口过小":          "  event_read_window_bytes: 65535\n",
		"读窗口过大":          "  event_read_window_bytes: 67108865\n",
		"会话保留过大":         "  session_record_ttl_hours: 169\n",
		"会话记录数过小":        "  session_record_max_per_user: 63\n",
		"会话记录数过大":        "  session_record_max_per_user: 8193\n",
		"health_file 相对": "  health_file: \"run/health.json\"\n",
	}
	for name, line := range cases {
		body := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
` + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

// TestStateCapacityZeroRejectedByValidate 覆盖 Load 之后消费者把字段清零的路径：
// 默认值只在 applyDefaults 生效，Validate 必须拒绝越界的零值。
func TestStateCapacityZeroRejectedByValidate(t *testing.T) {
	for name, mutate := range map[string]func(*Config){
		"session_record_ttl_hours":    func(c *Config) { c.State.SessionRecordTTLHours = 0 },
		"session_record_max_per_user": func(c *Config) { c.State.SessionRecordMaxPerUser = 0 },
		"event_read_window_bytes":     func(c *Config) { c.State.EventReadWindowBytes = 0 },
	} {
		cfg := validConfig(t)
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Fatalf("%s=0 必须被 Validate 拒绝", name)
		}
	}
}

func TestStateHealthFileAcceptsAbsolutePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "health.json")
	cfg, err := Load(writeConfig(t, minimalYAML+"  health_file: "+strconv.Quote(path)+"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.State.HealthFile != path {
		t.Fatalf("health_file = %q，期望 %q", cfg.State.HealthFile, path)
	}
}

func TestRuntimeCapacityDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	runtime := cfg.Runtime
	if runtime.MaintenanceIntervalSeconds != 600 {
		t.Fatalf("maintenance_interval_seconds 默认值 = %d", runtime.MaintenanceIntervalSeconds)
	}
	if runtime.RunMapMaxEntries != 4096 {
		t.Fatalf("run_map_max_entries 默认值 = %d", runtime.RunMapMaxEntries)
	}
	if runtime.ModsQueueMaxBytes != 32<<20 {
		t.Fatalf("mods_queue_max_bytes 默认值 = %d", runtime.ModsQueueMaxBytes)
	}
	if runtime.JudgmentRiskTTLHours != 24 || runtime.JudgmentRiskMaxSessions != 512 {
		t.Fatalf("judgment risk 默认值 = %d/%d", runtime.JudgmentRiskTTLHours, runtime.JudgmentRiskMaxSessions)
	}
}

func TestRuntimeCapacityRejectsOutOfRange(t *testing.T) {
	cases := map[string]string{
		"维护间隔过小":     "    maintenance_interval_seconds: 59\n",
		"维护间隔过大":     "    maintenance_interval_seconds: 86401\n",
		"run map 过小": "    run_map_max_entries: 255\n",
		"run map 过大": "    run_map_max_entries: 65537\n",
		"mods 队列过小":  "    mods_queue_max_bytes: 1048575\n",
		"mods 队列过大":  "    mods_queue_max_bytes: 268435457\n",
		"风险 TTL 过大":  "    judgment_risk_ttl_hours: 169\n",
		"风险会话数过大":    "    judgment_risk_max_sessions: 4097\n",
	}
	for name, line := range cases {
		body := minimalYAML + "runtime:\n" + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestRuntimeHookBudgetDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	hook := cfg.Runtime.Hook
	if hook.DecisionBudgetMS != 0 {
		t.Fatalf("decision_budget_ms 默认值 = %d，期望 0（按产品推导）", hook.DecisionBudgetMS)
	}
	if hook.ObserveBudgetMS != 200 || hook.ResponseReserveMS != 100 {
		t.Fatalf("hook 预算默认值 = %+v", hook)
	}
	if !hook.DeferPIDResolutionEnabled() {
		t.Fatal("defer_pid_resolution 默认必须为 true")
	}
}

func TestRuntimeHookBudgetExplicitValues(t *testing.T) {
	body := minimalYAML + `runtime:
  hook:
    decision_budget_ms: 1000
    observe_budget_ms: 200
    response_reserve_ms: 100
    defer_pid_resolution: false
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	hook := cfg.Runtime.Hook
	if hook.DecisionBudgetMS != 1000 {
		t.Fatalf("hook 预算 = %+v", hook)
	}
	if hook.DeferPIDResolutionEnabled() {
		t.Fatal("显式 defer_pid_resolution: false 必须被保留")
	}
}

func TestRuntimeHookBudgetValidation(t *testing.T) {
	cases := map[string]string{
		"observe 不小于 decision": `runtime:
  hook:
    decision_budget_ms: 500
    observe_budget_ms: 600
`,
		"预留不小于 decision": `runtime:
  hook:
    decision_budget_ms: 500
    response_reserve_ms: 600
`,
	}
	for name, block := range cases {
		if _, err := Load(writeConfig(t, minimalYAML+block)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestRuntimeHookBudgetRejectsOutOfRange(t *testing.T) {
	cases := map[string]string{
		"decision 过小": "    decision_budget_ms: 299\n",
		"decision 过大": "    decision_budget_ms: 60001\n",
		"observe 过小":  "    observe_budget_ms: 49\n",
		"预留过小":        "    response_reserve_ms: 19\n",
	}
	for name, line := range cases {
		body := minimalYAML + "runtime:\n  hook:\n" + line
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestClaudeCodeIntegrationBudget(t *testing.T) {
	body := minimalYAML + `integrations:
  claudecode:
    decision_budget_ms: 16000
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Integrations.ClaudeCode.DecisionBudgetMS != 16000 {
		t.Fatalf("decision_budget_ms = %d，期望 16000", cfg.Integrations.ClaudeCode.DecisionBudgetMS)
	}
}

func TestClaudeCodeIntegrationBudgetValidation(t *testing.T) {
	for _, line := range []string{
		"    decision_budget_ms: 0\n",
		"    decision_budget_ms: 300\n",
		"    decision_budget_ms: 29000\n",
	} {
		body := minimalYAML + "integrations:\n  claudecode:\n" + line
		if _, err := Load(writeConfig(t, body)); err != nil {
			t.Fatalf("%q 应被接受: %v", line, err)
		}
	}
	cases := map[string]string{
		"预算过小":    "integrations:\n  claudecode:\n    decision_budget_ms: 299\n",
		"越过客户端上限": "integrations:\n  claudecode:\n    decision_budget_ms: 29001\n",
		"observe 不小于 decision": "runtime:\n  hook:\n    observe_budget_ms: 600\n" +
			"integrations:\n  claudecode:\n    decision_budget_ms: 500\n",
		"预留不小于 decision": "runtime:\n  hook:\n    response_reserve_ms: 600\n" +
			"integrations:\n  claudecode:\n    decision_budget_ms: 500\n",
	}
	for name, block := range cases {
		if _, err := Load(writeConfig(t, minimalYAML+block)); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
}

func TestGRPCTLSLoopbackDefaultsToPlaintext(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Backend.GRPCTLS.Enabled != nil {
		t.Fatalf("未配置 enabled 时必须保持 nil，实际 %v", *cfg.Backend.GRPCTLS.Enabled)
	}
	if cfg.Backend.GRPCTLS.EffectiveEnabled(cfg.Backend.GRPCAddr) {
		t.Fatal("回环地址未配置 enabled 时应默认明文")
	}
	if cfg.Backend.GRPCTLS.AllowInsecure {
		t.Fatal("allow_insecure 默认必须为 false")
	}
}

func TestGRPCTLSNonLoopbackDefaultsToTLS(t *testing.T) {
	body := `backend:
  endpoint: "https://control.example.com"
  grpc_addr: "control.example.com:9443"
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("非回环默认 TLS 应被接受: %v", err)
	}
	if !cfg.Backend.GRPCTLS.EffectiveEnabled(cfg.Backend.GRPCAddr) {
		t.Fatal("非回环地址未配置 enabled 时应默认启用 TLS")
	}
}

func TestGRPCTLSRejectsNonLoopbackPlaintext(t *testing.T) {
	base := `backend:
  endpoint: "https://control.example.com"
  grpc_addr: "control.example.com:9443"
`
	tail := `state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	_, err := Load(writeConfig(t, base+`  grpc_tls:
    enabled: false
`+tail))
	if err == nil {
		t.Fatal("非回环显式关闭 TLS 且未 allow_insecure 时必须被拒绝")
	}
	if !strings.Contains(err.Error(), "allow_insecure") {
		t.Fatalf("错误信息必须提示 allow_insecure，实际: %v", err)
	}
	cfg, err := Load(writeConfig(t, base+`  grpc_tls:
    enabled: false
    allow_insecure: true
`+tail))
	if err != nil {
		t.Fatalf("显式 allow_insecure 时应接受非回环明文: %v", err)
	}
	if cfg.Backend.GRPCTLS.EffectiveEnabled(cfg.Backend.GRPCAddr) {
		t.Fatal("显式 enabled: false 时有效 TLS 必须为 false")
	}
}

func TestGRPCTLSRejectsEnabledWithAllowInsecure(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:9443", "control.example.com:9443"} {
		body := `backend:
  endpoint: "https://control.example.com"
  grpc_addr: "` + addr + `"
  grpc_tls:
    enabled: true
    allow_insecure: true
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
		if _, err := Load(writeConfig(t, body)); err == nil {
			t.Fatalf("enabled 与 allow_insecure 同时为 true 应被拒绝（%s）", addr)
		}
	}
}

func TestGRPCTLSCAFileCheckedOnlyWhenEffective(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-ca.pem")
	quotedMissing := strconv.Quote(missing)
	loopback := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
  grpc_tls:
    enabled: false
    ca_file: ` + quotedMissing + `
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	if _, err := Load(writeConfig(t, loopback)); err != nil {
		t.Fatalf("未启用 TLS 时不应校验 ca_file: %v", err)
	}
	disabled := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
  grpc_tls:
    enabled: true
    ca_file: ` + quotedMissing + `
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	if _, err := Load(writeConfig(t, disabled)); err == nil {
		t.Fatal("启用 TLS 时不可读的 ca_file 必须被拒绝")
	}
}

func TestGRPCTLSRejectsUnknownField(t *testing.T) {
	body := `backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
  grpc_tls:
    enabled: false
    bogus: true
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("backend.grpc_tls 的未知字段应被拒绝")
	}
}

func TestRuntimeHookBudgetRejectsUnknownField(t *testing.T) {
	body := minimalYAML + "runtime:\n  hook:\n    bogus_budget_ms: 100\n"
	if _, err := Load(writeConfig(t, body)); err == nil {
		t.Fatal("runtime.hook 的未知字段应被拒绝")
	}
}

// TestSampleAgentConfigLoads 保证仓库内示例配置始终通过严格校验（含 runtime.egress）。
func TestSampleAgentConfigLoads(t *testing.T) {
	path := filepath.Join("..", "..", "..", "configs", "agent.yaml")
	if _, err := Load(path); err != nil {
		t.Fatalf("示例配置 configs/agent.yaml 校验失败: %v", err)
	}
}

// TestEgressVerifiedDefaultsOn 确认出口控制能力随安装/升级默认可用，不需要
// 用户手动写入 verified；显式 false 仍可回退到 pending_review。
func TestEgressVerifiedDefaultsOn(t *testing.T) {
	if !(EgressConfig{}).VerifiedEnabled() {
		t.Fatal("未配置 runtime.egress.verified 时应默认启用出口控制")
	}
	disabled := false
	if (EgressConfig{Verified: &disabled}).VerifiedEnabled() {
		t.Fatal("显式 verified: false 应保持 pending_review")
	}
	enabled := true
	if !(EgressConfig{Verified: &enabled}).VerifiedEnabled() {
		t.Fatal("显式 verified: true 应启用出口控制")
	}
}

// TestLoadEgressVerifiedDefault 确认 YAML 省略 verified 时按启用处理。
func TestLoadEgressVerifiedDefault(t *testing.T) {
	body := minimalYAML + "runtime:\n  egress:\n    enabled: false\n"
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if !cfg.Runtime.Egress.VerifiedEnabled() {
		t.Fatal("省略 verified 时能力应为 supported")
	}
}
