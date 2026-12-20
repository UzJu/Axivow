package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestDeepSeekHarnessInstallGateAndOptions(t *testing.T) {
	adapterValue := integration.NewDeepSeekHarness()
	cfg := config.Config{}
	cfg.State.EventSpoolFile = filepath.Join(t.TempDir(), "events.jsonl")
	cfg.Integrations.DeepSeekHarness.Profile = "web"

	if shouldInstall(true, &cfg, adapterValue) {
		t.Fatal("deepseek_harness 默认关闭，安装必须跳过")
	}
	if shouldInstall(true, nil, adapterValue) {
		t.Fatal("配置未加载时不能确认 opt-in，安装必须跳过")
	}
	if reason := skipInstallReason(&cfg, adapterValue); !strings.Contains(reason, "integrations.deepseek_harness.enabled=false") {
		t.Fatalf("skip reason = %q", reason)
	}

	cfg.Integrations.DeepSeekHarness.Enabled = true
	cfg.Integrations.DeepSeekHarness.FailClosed = true
	cfg.Integrations.DeepSeekHarness.HookTimeoutSeconds = 7
	cfg.Integrations.DeepSeekHarness.MaxObserveInflight = 9
	cfg.Integrations.DeepSeekHarness.BinaryPath = "/opt/dsh"
	if !shouldInstall(true, &cfg, adapterValue) {
		t.Fatal("enabled=true 时安装不应被跳过")
	}
	if !shouldInstall(false, &cfg, adapterValue) {
		t.Fatal("卸载不受 enabled 影响")
	}

	opts := installOptionsFor(adapterValue, &cfg, "/home/user", "/opt/axivow/axivow-agent", "/opt/axivow/agent.yaml", integration.InstallPaths{})
	if opts.ProductProfile != "web" || opts.ProductBinaryPath != "/opt/dsh" {
		t.Fatalf("opts = %+v", opts)
	}
	if opts.HookTimeoutSeconds != 7 || opts.MaxObserveInflight != 9 || !opts.PluginFailClosed {
		t.Fatalf("opts = %+v", opts)
	}
	if opts.HelperStatePath == "" {
		t.Fatal("helper state path must be wired for the plugin")
	}

	if got := integrationConfigKey("deepseek-harness"); got != "deepseek_harness" {
		t.Fatalf("config key = %q", got)
	}
	if got := integrationConfigKey("qoder-cn"); got != "qoder_cn" {
		t.Fatalf("config key = %q", got)
	}
}

// CLI 用法错误必须是 Claude Code 的非阻断退出码（1），不能是会阻断
// PreToolUse/UserPromptSubmit 的 exit 2；真正的 deny 只通过 Hook JSON 输出。
func TestRunHookCommandFlagErrorIsNonBlocking(t *testing.T) {
	if code := runHookCommand([]string{"-not-a-real-flag"}); code != 1 {
		t.Fatalf("参数解析失败退出码 = %d，期望 1", code)
	}
}

// Codex 安装命令携带 --managed-by axivow；其他取值按用法错误退出 1。
func TestRunHookCommandRejectsForeignManagedBy(t *testing.T) {
	if code := runHookCommand([]string{"--managed-by", "someone-else"}); code != 1 {
		t.Fatalf("未知 --managed-by 退出码 = %d，期望 1", code)
	}
}

func TestShouldInstallRespectsCodexEnabled(t *testing.T) {
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	claudeAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("claude-code"))
	if !ok {
		t.Fatal("缺少 claude-code adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.Codex.Enabled = &disabled
	if shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("enabled=false 时应跳过 Codex 安装")
	}
	if !shouldInstall(false, cfg, codexAdapter) {
		t.Fatal("卸载不应受 enabled=false 影响")
	}
	if !shouldInstall(true, cfg, claudeAdapter) {
		t.Fatal("其他产品不受 Codex 开关影响")
	}
	if shouldInstall(true, nil, codexAdapter) {
		t.Fatal("配置不可用时应跳过 Codex 安装（无法确认 enabled）")
	}
	if !shouldInstall(false, nil, codexAdapter) {
		t.Fatal("配置不可用不应影响卸载")
	}
	enabled := true
	cfg.Integrations.Codex.Enabled = &enabled
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("enabled=true 时应安装")
	}
}

// 生产默认路径在 per-user helper 内执行 HandleHook，那里拿到的 PID 是 helper。
// Hook 进程必须在调用 helper 之前就记录自己，否则 Kill Switch 无法沿 PPID
// 解析出真正的 AI 客户端。
func TestRecordHookSessionPIDRecordsCurrentHookProcess(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	payload := []byte(`{"session_id":"sess-main-1","hook_event_name":"PreToolUse"}`)
	recordHookSessionPID(spool, "codex", payload)

	rec, err := runtime.LoadSessionPID(dir, "sess-main-1")
	if err != nil {
		t.Fatalf("应写入会话记录: %v", err)
	}
	if rec.Product != "codex" {
		t.Fatalf("product = %q，期望 codex", rec.Product)
	}
	switch rec.EffectivePIDKind() {
	case runtime.PIDKindHook:
		// 测试进程的祖先链里没有产品客户端时保留 hook 记录。
		if rec.PID != os.Getpid() {
			t.Fatalf("hook 记录 PID = %d，期望当前进程 %d", rec.PID, os.Getpid())
		}
	case runtime.PIDKindClient:
		// 测试进程恰好运行在产品客户端之下时允许解析成客户端。
		if rec.PID <= 0 {
			t.Fatalf("client 记录 PID 无效: %d", rec.PID)
		}
	default:
		t.Fatalf("未知 pid_kind: %q", rec.PIDKind)
	}
}

func TestRecordHookSessionPIDSkipsPayloadWithoutSession(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	recordHookSessionPID(spool, "codex", []byte(`{"hook_event_name":"PreToolUse"}`))
	recordHookSessionPID(spool, "codex", []byte("not json"))
	recordHookSessionPID(spool, "", []byte(`{"session_id":"sess-main-2"}`))
	recordHookSessionPID("", "codex", []byte(`{"session_id":"sess-main-3"}`))

	entries, err := os.ReadDir(filepath.Join(dir, "sessions"))
	if err == nil && len(entries) != 0 {
		t.Fatalf("缺少 session_id 或 spool 时不应写入记录，实际 %d 条", len(entries))
	}
}

// Hook 预记录必须与各产品 adapter 的 NativeSessionID 规则一致，避免 helper
// 抑制 adapter PID 写入后（例如 Cursor conversation_id-only）会话记录缺失。
func TestRecordHookSessionPIDUsesProductSessionKeys(t *testing.T) {
	cases := []struct {
		name    string
		product string
		payload string
		want    string
	}{
		{"cursor conversation_id", "cursor", `{"conversation_id":"conv-1","hook_event_name":"preToolUse"}`, "conv-1"},
		{"cursor conversation_id 优先", "cursor", `{"conversation_id":"conv-1","session_id":"sess-lower","hook_event_name":"preToolUse"}`, "conv-1"},
		{"cursor conversationId", "cursor", `{"conversationId":"conv-camel","hook_event_name":"preToolUse"}`, "conv-camel"},
		{"cline taskId", "cline", `{"taskId":"task-1","hookName":"PreToolUse"}`, "task-1"},
		{"run_id", "claude-code", `{"run_id":"run-1","hook_event_name":"PreToolUse"}`, "run-1"},
		{"sessionId", "claude-code", `{"sessionId":"camel-sess","hook_event_name":"PreToolUse"}`, "camel-sess"},
		{"openclaw event.sessionId", "openclaw", `{"event":{"sessionId":"ev-sess"},"hook_event_name":"x"}`, "ev-sess"},
		{"openclaw ctx.sessionId", "openclaw", `{"ctx":{"sessionId":"ctx-sess"},"hook_event_name":"x"}`, "ctx-sess"},
		{"deepseek ctx.session_id", "deepseek-harness", `{"ctx":{"session_id":"dsh-sess"},"hook_event_name":"x"}`, "dsh-sess"},
		{"hermes extra parent", "hermes", `{"extra":{"parent_session_id":"parent-1"},"hook_event_name":"x"}`, "parent-1"},
	}
	for _, tc := range cases {
		if got := hookSessionIDForProduct(tc.product, []byte(tc.payload)); got != tc.want {
			t.Errorf("%s: session = %q，期望 %q", tc.name, got, tc.want)
		}
	}
	transcript := hookSessionIDForProduct("codex", []byte(`{"hook_event_name":"PreToolUse","transcript_path":"/tmp/codex.jsonl"}`))
	if !strings.HasPrefix(transcript, "transcript-") {
		t.Errorf("transcript 合成会话 = %q", transcript)
	}

	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	recordHookSessionPID(spool, "cursor", []byte(`{"hook_event_name":"beforeSubmitPrompt","conversation_id":"conv-only","cursor_version":"3.2.16","prompt":"hi"}`))
	rec, err := runtime.LoadSessionPID(dir, "conv-only")
	if err != nil {
		t.Fatalf("Cursor conversation_id-only 应写入会话记录: %v", err)
	}
	if rec.Product != "cursor" || rec.HookPID != os.Getpid() {
		t.Fatalf("record = %+v", rec)
	}
}

// writeHookTestConfig 写入 Hook 入口可加载的最小配置，返回配置路径和事件
// spool 路径。backend.offline 跳过网络端点校验。
func writeHookTestConfig(t *testing.T) (configPath, spoolPath string) {
	t.Helper()
	dir := t.TempDir()
	spoolPath = filepath.Join(dir, "events.jsonl")
	configPath = filepath.Join(dir, "agent.yaml")
	body := fmt.Sprintf(`backend:
  offline: true
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
`, filepath.Join(dir, "identity"), filepath.Join(dir, "policy.json"), spoolPath)
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	return configPath, spoolPath
}

// replaceStdin 把 os.Stdin 指向给定内容，测试结束时恢复。
func replaceStdin(t *testing.T, data []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("写入测试 stdin: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("打开测试 stdin: %v", err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = old
		_ = f.Close()
	})
}

// discardStdout 把 os.Stdout 指向临时文件，避免本地回退写出的决策污染测试输出。
func discardStdout(t *testing.T) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdout-*")
	if err != nil {
		t.Fatalf("创建测试 stdout: %v", err)
	}
	old := os.Stdout
	os.Stdout = f
	t.Cleanup(func() {
		os.Stdout = old
		_ = f.Close()
	})
}

// 超过 1 MiB 的 Hook 输入在 adapter 解析前就被拒绝；此时必须写覆盖缺口，
// 而不是静默丢弃事件。detail 不得包含输入原文。
func TestRunHookCommandOversizeRecordsCoverageGap(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	replaceStdin(t, bytes.Repeat([]byte("s"), 1<<20+1))

	if code := runHookCommand([]string{"--agent", "codex", "--config", configPath}); code != 1 {
		t.Fatalf("超限输入退出码 = %d，期望 1", code)
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("记录数 = %d，期望 1 条覆盖缺口", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != runtime.CoverageGapEventName {
		t.Fatalf("native_event_name = %q，期望 %q", rec.NativeEventName, runtime.CoverageGapEventName)
	}
	if rec.Fields["reason"] != "hook_input_unchecked" {
		t.Fatalf("reason = %v", rec.Fields["reason"])
	}
	if rec.AgentProduct != "codex" {
		t.Fatalf("agent_product = %q，期望 codex", rec.AgentProduct)
	}
	detail, _ := rec.Fields["detail"].(string)
	if strings.Contains(detail, "ssssssss") {
		t.Fatalf("detail 不得包含输入原文: %q", detail)
	}
}

// helper 已应答且明确拒绝（非 200）时，Hook 不得本地重跑，也不得把拒绝写成
// AxivowHelperUnavailable：原因写 stderr，退出码是非阻断的 1。
func TestRunHookCommandHelperRejectionDoesNotFallBack(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "产品 codex 未提供同步 Hook 处理", http.StatusNotImplemented)
	}))
	t.Cleanup(srv.Close)
	if err := helper.SaveState(helper.StatePath(spoolPath), helper.State{URL: srv.URL, Capability: "cap-test"}); err != nil {
		t.Fatal(err)
	}
	replaceStdin(t, []byte(`{"hook_event_name":"PreToolUse"}`))

	if code := runHookCommand([]string{"--agent", "codex", "--config", configPath}); code != 1 {
		t.Fatalf("helper 明确拒绝时退出码 = %d，期望 1", code)
	}
	if _, err := os.Stat(spoolPath); !os.IsNotExist(err) {
		data, _ := os.ReadFile(spoolPath)
		t.Fatalf("helper 明确拒绝时不得写事件（含 AxivowHelperUnavailable）：%s", data)
	}
}

// helper 不可达（传输错误）仍走本地回退，并显式记录 AxivowHelperUnavailable。
func TestRunHookCommandFallsBackWhenHelperUnreachable(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := helper.SaveState(helper.StatePath(spoolPath), helper.State{URL: url, Capability: "cap-test"}); err != nil {
		t.Fatal(err)
	}
	replaceStdin(t, []byte(`{"hook_event_name":"PreToolUse"}`))

	if code := runHookCommand([]string{"--agent", "codex", "--config", configPath}); code != 0 {
		t.Fatalf("helper 不可达时应本地回退，退出码 = %d，期望 0", code)
	}
	data, err := os.ReadFile(spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "AxivowHelperUnavailable") {
		t.Fatalf("spool 缺少 AxivowHelperUnavailable：%s", data)
	}
}

// Kilo 的 helper.json 必须与事件 spool 同目录；策略缓存目录不同时尤其不能
// 复用 policy_cache_file 所在的目录。
func TestInstallOptionsForKiloUsesEventSpoolHelperState(t *testing.T) {
	dir := t.TempDir()
	spoolPath := filepath.Join(dir, "spool", "events.jsonl")
	policyPath := filepath.Join(dir, "cache", "policy.json")
	cfg := &config.Config{}
	cfg.State.EventSpoolFile = spoolPath
	cfg.State.PolicyCacheFile = policyPath

	kiloAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("kilocode"))
	if !ok {
		t.Fatal("缺少 kilocode adapter")
	}
	opts := installOptionsFor(kiloAdapter, cfg, dir, "/opt/axivow/axivow-agent", filepath.Join(dir, "agent.yaml"), integration.InstallPaths{
		ProductStatePath: policyPath,
	})
	want := filepath.Join(dir, "spool", "helper.json")
	if opts.HelperStatePath != want {
		t.Fatalf("HelperStatePath = %q，期望事件 spool 目录下的 %q", opts.HelperStatePath, want)
	}
	if opts.HelperStatePath == filepath.Join(dir, "cache", "helper.json") {
		t.Fatalf("HelperStatePath 不得回落到策略缓存目录: %q", opts.HelperStatePath)
	}

	withoutConfig := installOptionsFor(kiloAdapter, nil, dir, "/opt/axivow/axivow-agent", filepath.Join(dir, "agent.yaml"), integration.InstallPaths{})
	if withoutConfig.HelperStatePath != "" {
		t.Fatalf("配置不可用时 HelperStatePath 应为空，得到 %q", withoutConfig.HelperStatePath)
	}
}

func TestShouldInstallRespectsKilocodeEnabled(t *testing.T) {
	registry := integration.DefaultAdapters()
	kiloAdapter, ok := registry.Get(adapter.ProductID("kilocode"))
	if !ok {
		t.Fatal("缺少 kilocode adapter")
	}
	codexAdapter, ok := registry.Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.Kilocode.Enabled = &disabled
	if shouldInstall(true, cfg, kiloAdapter) {
		t.Fatal("integrations.kilocode.enabled=false 时应跳过 Kilo 安装")
	}
	if !shouldInstall(false, cfg, kiloAdapter) {
		t.Fatal("卸载不应受 Kilo enabled=false 影响")
	}
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("Codex 不受 Kilo 开关影响")
	}
	if shouldInstall(true, nil, kiloAdapter) {
		t.Fatal("配置不可用时应跳过 Kilo 安装（无法确认 enabled）")
	}
	enabled := true
	cfg.Integrations.Kilocode.Enabled = &enabled
	if !shouldInstall(true, cfg, kiloAdapter) {
		t.Fatal("enabled=true 时应安装 Kilo")
	}
}
