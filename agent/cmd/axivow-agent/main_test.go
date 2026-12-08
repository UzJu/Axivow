package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// Kilo 与 Codex 共用 CLI 入口的超限保护：超过 1 MiB 时写覆盖缺口，
// 而不是静默丢弃；detail 不得包含输入原文。
func TestRunHookCommandOversizeRecordsCoverageGapKilo(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	replaceStdin(t, bytes.Repeat([]byte("s"), 1<<20+1))

	if code := runHookCommand([]string{"--agent", "kilocode", "--config", configPath}); code != 1 {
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
	if rec.AgentProduct != "kilocode" {
		t.Fatalf("agent_product = %q，期望 kilocode", rec.AgentProduct)
	}
	detail, _ := rec.Fields["detail"].(string)
	if strings.Contains(detail, "ssssssss") {
		t.Fatalf("detail 不得包含输入原文: %q", detail)
	}
}

func TestShouldInstallRespectsWorkBuddyEnabled(t *testing.T) {
	workBuddyAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("缺少 workbuddy adapter")
	}
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.WorkBuddy.Enabled = &disabled
	if shouldInstall(true, cfg, workBuddyAdapter) {
		t.Fatal("enabled=false 时应跳过 WorkBuddy 安装")
	}
	if !shouldInstall(false, cfg, workBuddyAdapter) {
		t.Fatal("卸载不应受 WorkBuddy enabled=false 影响")
	}
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("其他产品不受 WorkBuddy 开关影响")
	}
	if shouldInstall(true, nil, workBuddyAdapter) {
		t.Fatal("配置不可用时应跳过 WorkBuddy 安装（无法确认 enabled）")
	}
}

// 每个产品读取自己的配置块；WorkBuddy 没有短超时，Claude Code 不消费超时。
func TestHookTimeoutsUsePerProductConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Codex.HookTimeoutSeconds = 8
	cfg.Integrations.Codex.HookTimeoutShortSeconds = 2
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 30

	if normal, short := hookTimeouts(cfg, adapter.ProductID("codex")); normal != 8 || short != 2 {
		t.Fatalf("codex 超时 = %d/%d，期望 8/2", normal, short)
	}
	if normal, short := hookTimeouts(cfg, adapter.ProductID("workbuddy")); normal != 30 || short != 0 {
		t.Fatalf("workbuddy 超时 = %d/%d，期望 30/0", normal, short)
	}
	if normal, short := hookTimeouts(cfg, adapter.ProductID("claude-code")); normal != 0 || short != 0 {
		t.Fatalf("claude-code 超时 = %d/%d，期望 0/0", normal, short)
	}
}

// 配置加载失败时 WorkBuddy 必须被跳过安装：adapter 不做默认归一化，写入
// "timeout": 0 会绕过 1–120 约定。配置不可用时无法确认 enabled，所有带安装
// 开关的产品都跳过；无开关的产品与 enabled=false 仍按原规则处理。
func TestWorkBuddyInstallSkippedWithoutLoadedConfig(t *testing.T) {
	workBuddyAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("缺少 workbuddy adapter")
	}
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	claudeAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("claude-code"))
	if !ok {
		t.Fatal("缺少 claude-code adapter")
	}

	if reason := skipInstallReason(nil, workBuddyAdapter); reason == "" {
		t.Fatal("cfg=nil 时必须跳过 WorkBuddy 安装，避免写入 timeout 0")
	}
	if reason := skipInstallReason(nil, codexAdapter); reason == "" {
		t.Fatal("cfg=nil 时无法确认 enabled，应跳过 Codex 安装")
	}
	if reason := skipInstallReason(nil, claudeAdapter); reason != "" {
		t.Fatalf("cfg=nil 不应跳过无安装开关的 Claude Code：%s", reason)
	}

	cfg := &config.Config{}
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 10
	if reason := skipInstallReason(cfg, workBuddyAdapter); reason != "" {
		t.Fatalf("已加载配置但合法超时时不应跳过：%s", reason)
	}

	disabled := false
	cfg.Integrations.WorkBuddy.Enabled = &disabled
	if reason := skipInstallReason(cfg, workBuddyAdapter); reason == "" {
		t.Fatal("enabled=false 时应跳过 WorkBuddy 安装")
	}
}

// 输入超过 1 MiB 时必须先输出合法 {} 再返回非阻断退出码 1：WorkBuddy 把空
// stdout 当非法 JSON，Claude Code/Codex 则把 {} 视为无意见。
func TestRunHookCommandOversizeWritesNoOpinion(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdin, oldStdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	defer func() {
		os.Stdin, os.Stdout = oldStdin, oldStdout
		_ = inR.Close()
		_ = outR.Close()
	}()

	go func() {
		_, _ = inW.Write(bytes.Repeat([]byte("a"), 1<<20+1))
		_ = inW.Close()
	}()

	code := runHookCommand(nil)
	_ = outW.Close()
	out, readErr := io.ReadAll(outR)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if code != 1 {
		t.Fatalf("超限输入退出码 = %d，期望 1", code)
	}
	if string(out) != "{}\n" {
		t.Fatalf("超限输入 stdout = %q，期望 %q", out, "{}\n")
	}
}

// TestHookExitCode 覆盖 fail-closed 退出码组合：只有 hermes + fail_closed +
// FailClosedError 才升级为 2；其他产品与普通错误保持 1。
func TestHookExitCode(t *testing.T) {
	failClosedErr := &integration.FailClosedError{Reason: "internal error"}
	otherErr := errors.New("internal error")
	cases := []struct {
		name       string
		agentID    string
		failClosed bool
		err        error
		want       int
	}{
		{"hermes fail-closed FailClosedError", productHermes, true, failClosedErr, 2},
		{"hermes fail-closed other error", productHermes, true, otherErr, 1},
		{"hermes fail-open FailClosedError", productHermes, false, failClosedErr, 1},
		{"claude-code fail-closed FailClosedError", "claude-code", true, failClosedErr, 1},
		{"codex fail-closed FailClosedError", "codex", true, failClosedErr, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hookExitCode(tc.agentID, tc.failClosed, tc.err); got != tc.want {
				t.Fatalf("hookExitCode(%q, %v, %v) = %d，期望 %d", tc.agentID, tc.failClosed, tc.err, got, tc.want)
			}
		})
	}
}

// saveTestHelperState 写入指向测试 HTTP 服务的 helper 状态。
func saveTestHelperState(t *testing.T, spoolPath, url string) {
	t.Helper()
	if err := helper.SaveState(helper.StatePath(spoolPath), helper.State{URL: url, Capability: "cap-test"}); err != nil {
		t.Fatalf("写入 helper 状态: %v", err)
	}
}

// 同步事件继续走 /v1/hook 并原样写回 helper 决策。
func TestRunHookCommandSynchronousEventUsesHookEndpoint(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/v1/hook" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"decision":"block","reason":"deny-by-test"}`))
	}))
	t.Cleanup(srv.Close)
	saveTestHelperState(t, spoolPath, srv.URL)
	replaceStdin(t, []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"ls"}}`))

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("退出码 = %d，期望 0", code)
	}
	if out != `{"decision":"block","reason":"deny-by-test"}` {
		t.Fatalf("stdout = %q", out)
	}
	if len(paths) != 1 || paths[0] != "/v1/hook" {
		t.Fatalf("请求路径 = %v，期望 [/v1/hook]", paths)
	}
}

// 观察事件走 /v1/events 批量接口：不等待决策、不向 stdout 写任何内容。
func TestRunHookCommandObservationEventUsesBatchEndpoint(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	var paths []string
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		if r.URL.Path != "/v1/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":1}`))
	}))
	t.Cleanup(srv.Close)
	saveTestHelperState(t, spoolPath, srv.URL)
	replaceStdin(t, []byte(`{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Bash"}`))

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PostToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("退出码 = %d，期望 0", code)
	}
	if out != "" {
		t.Fatalf("观察事件不得写 stdout，实际 %q", out)
	}
	if len(paths) != 1 || paths[0] != "/v1/events" {
		t.Fatalf("请求路径 = %v，期望 [/v1/events]", paths)
	}
	if len(bodies) != 1 || !strings.Contains(bodies[0], `"PostToolUse"`) || !strings.Contains(bodies[0], `"events"`) {
		t.Fatalf("批量请求体 = %v", bodies)
	}
}

// helper 不可达时观察事件回退本地：只写 spool，stdout 保持为空，不伪造决策。
func TestRunHookCommandObservationEventFallsBackWithoutDecision(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	saveTestHelperState(t, spoolPath, url)
	replaceStdin(t, []byte(`{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Bash"}`))

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PostToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("helper 不可达时应本地回退，退出码 = %d，期望 0", code)
	}
	if out != "" {
		t.Fatalf("本地回退不得写 stdout，实际 %q", out)
	}
	data, err := os.ReadFile(spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "AxivowHelperUnavailable") || !strings.Contains(string(data), "PostToolUse") {
		t.Fatalf("spool 应包含覆盖缺口与观察事件：%s", data)
	}
}

// TestObserveOnlyEventRouting 固定 M1 的路由边界：只有 Claude Code 的 5 个
// 同步控制点走决策路径，其余 Claude Code 事件与所有其他产品保持原语义。
func TestObserveOnlyEventRouting(t *testing.T) {
	cases := []struct {
		product string
		event   string
		want    bool
	}{
		{"claude-code", "UserPromptSubmit", false},
		{"claude-code", "PreToolUse", false},
		{"claude-code", "PermissionRequest", false},
		{"claude-code", "ConfigChange", false},
		{"claude-code", "PostToolBatch", false},
		{"claude-code", "PostToolUse", true},
		{"claude-code", "MessageDisplay", true},
		{"claude-code", "", false},
		{"codex", "PostToolUse", false},
		{"hermes", "post_tool_call", false},
	}
	for _, tc := range cases {
		if got := observeOnlyEvent(tc.product, tc.event); got != tc.want {
			t.Errorf("observeOnlyEvent(%q, %q) = %v，期望 %v", tc.product, tc.event, got, tc.want)
		}
	}
}

// TestHookBudgetDerivedFromClientTimeout 固定预算不变量：探针等待严格小于
// 产品客户端超时，内部授权/研判预算之和不超过等待上限。
func TestHookBudgetDerivedFromClientTimeout(t *testing.T) {
	cfg := &config.Config{}
	products := []adapter.ProductID{
		"claude-code", "codex", "cursor", "kilocode", "openclaw",
		"qoder", "qoder-cn", "workbuddy", "hermes", "cline", "deepseek-harness",
	}
	for _, product := range products {
		client := clientBudgetMS(cfg, product, runtime.PolicyBundle{})
		b := hookBudget(cfg, product, runtime.PolicyBundle{})
		if b.WaitMS >= client {
			t.Fatalf("%s: WaitMS=%d 必须小于客户端预算 %d", product, b.WaitMS, client)
		}
		if b.JudgeMS+storeReserveForTest > b.WaitMS {
			t.Fatalf("%s: 内部预算超限 %+v", product, b)
		}
	}
}

const storeReserveForTest = 50

// decision_budget_ms 是唯一允许覆盖客户端预算的配置；Override 后仍是
// WaitMS < decision_budget_ms。
func TestHookBudgetHonorsDecisionBudgetOverride(t *testing.T) {
	cfg := &config.Config{}
	cfg.Runtime.Hook.DecisionBudgetMS = 500
	cfg.Runtime.Hook.ResponseReserveMS = 100
	b := hookBudget(cfg, "claude-code", runtime.PolicyBundle{})
	if b.WaitMS >= 500 {
		t.Fatalf("decision_budget_ms=500 时 WaitMS=%d 必须更小", b.WaitMS)
	}
	if b.JudgeMS > 500-b.ReserveMS {
		t.Fatalf("JudgeMS=%d 超出预算", b.JudgeMS)
	}
}

// TestHookBudgetKilocoverSlowJudgment 确认 Kilo 默认 1500ms 必须给同步研判留出足够时间。
func TestHookBudgetKilocoverSlowJudgment(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Kilocode.HookTimeoutMS = 1500
	b := hookBudget(cfg, "kilocode", runtime.PolicyBundle{})
	if b.WaitMS >= 1500 {
		t.Fatalf("WaitMS=%d 必须小于 1500", b.WaitMS)
	}
	if b.JudgeMS < 350 {
		t.Fatalf("JudgeMS=%d 必须覆盖慢研判", b.JudgeMS)
	}
}

func syncPolicy(timeoutMS int) runtime.PolicyBundle {
	return runtime.PolicyBundle{Runtime: runtime.Policy{
		Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{Enabled: true, TimeoutMS: timeoutMS}},
	}}
}

// Claude Code 安装器不写客户端 timeout。策略允许 15000ms 同步研判时，预算必须
// 按策略对齐而不是停在 2000ms，同时严格低于客户端最紧的 30s 同步 Hook 上限。
func TestHookBudgetClaudeCodeAlignsWithPolicyTimeout(t *testing.T) {
	b := hookBudget(&config.Config{}, "claude-code", syncPolicy(15000))
	if b.WaitMS >= claudeCodeMaxClientBudgetMS {
		t.Fatalf("WaitMS=%d 必须严格小于客户端上限 %d", b.WaitMS, claudeCodeMaxClientBudgetMS)
	}
	if b.ClientMS <= defaultClientBudgetMS {
		t.Fatalf("ClientMS=%d 必须按策略超时抬升", b.ClientMS)
	}
	// helper 等待上限为 15000ms，扣掉落盘预留后仍须覆盖 2.5s 以上的慢研判。
	if b.JudgeMS < 14000 {
		t.Fatalf("JudgeMS=%d 不足以覆盖策略允许的 15000ms 研判", b.JudgeMS)
	}
}

// 策略超时再大也只能压到 29s 安全上限，内部等待仍受 helper 的 15s 上限约束。
func TestHookBudgetClaudeCodeCapsPolicyTimeout(t *testing.T) {
	b := hookBudget(&config.Config{}, "claude-code", syncPolicy(60000))
	if b.ClientMS != claudeCodeMaxClientBudgetMS {
		t.Fatalf("ClientMS=%d，期望安全上限 %d", b.ClientMS, claudeCodeMaxClientBudgetMS)
	}
	if b.WaitMS > helper.MaxWaitMS {
		t.Fatalf("WaitMS=%d 超过 helper 等待上限 %d", b.WaitMS, helper.MaxWaitMS)
	}
	if b.WaitMS >= b.ClientMS {
		t.Fatalf("WaitMS=%d 必须小于客户端预算 %d", b.WaitMS, b.ClientMS)
	}
}

// 显式 integrations.claudecode.decision_budget_ms 优先于策略推导，且不影响其他产品。
func TestHookBudgetClaudeCodeExplicitDecisionBudget(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 8000
	b := hookBudget(cfg, "claude-code", syncPolicy(15000))
	if b.ClientMS != 8000 {
		t.Fatalf("ClientMS=%d，期望显式 8000", b.ClientMS)
	}
	if b.WaitMS >= 8000 {
		t.Fatalf("WaitMS=%d 必须小于显式预算 8000", b.WaitMS)
	}
	if b.JudgeMS < 7000 {
		t.Fatalf("JudgeMS=%d 未覆盖显式预算内的研判", b.JudgeMS)
	}
	// 显式小预算必须按原值生效，不被默认 2000ms 抬高。
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 500
	if small := hookBudget(cfg, "claude-code", runtime.PolicyBundle{}); small.ClientMS != 500 {
		t.Fatalf("显式 500ms 预算被改为 %d", small.ClientMS)
	}
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 8000
	plain := &config.Config{}
	if got, want := hookBudget(cfg, "kilocode", syncPolicy(15000)), hookBudget(plain, "kilocode", runtime.PolicyBundle{}); got != want {
		t.Fatalf("kilocode 预算受 Claude Code 字段影响: got %+v want %+v", got, want)
	}
}

// 同步研判未启用时保持保守默认预算，不因策略文件存在而延长等待。
func TestHookBudgetClaudeCodeDefaultsWithoutSync(t *testing.T) {
	b := hookBudget(&config.Config{}, "claude-code", runtime.PolicyBundle{
		Runtime: runtime.Policy{Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{TimeoutMS: 15000}}},
	})
	if b.ClientMS != defaultClientBudgetMS {
		t.Fatalf("ClientMS=%d，同步未启用时期望默认 %d", b.ClientMS, defaultClientBudgetMS)
	}
	if b.WaitMS >= defaultClientBudgetMS {
		t.Fatalf("WaitMS=%d 必须小于默认预算", b.WaitMS)
	}
}

// runtime.hook.decision_budget_ms 仍是所有产品（含 Claude Code）的最终覆盖。
func TestHookBudgetGlobalOverrideBeatsClaudeCodeField(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 16000
	cfg.Runtime.Hook.DecisionBudgetMS = 1000
	b := hookBudget(cfg, "claude-code", syncPolicy(15000))
	if b.ClientMS != 1000 {
		t.Fatalf("ClientMS=%d，全局 decision_budget_ms 必须优先", b.ClientMS)
	}
}

// TestHookEventNameFallsBackToPayload 覆盖 --event 缺失时的路由来源。
func TestHookEventNameFallsBackToPayload(t *testing.T) {
	payload := []byte(`{"hook_event_name":"PostToolUse","session_id":"s1"}`)
	if got := hookEventName("", payload); got != "PostToolUse" {
		t.Fatalf("payload 事件名 = %q，期望 PostToolUse", got)
	}
	if got := hookEventName("PreToolUse", payload); got != "PreToolUse" {
		t.Fatalf("flag 事件名 = %q，期望 PreToolUse", got)
	}
	if got := hookEventName("", []byte("not json")); got != "" {
		t.Fatalf("不可解析载荷应返回空事件名，得到 %q", got)
	}
}

// TestHelperServerOptionsCarryJudgmentRiskLimits 验证 helper 的 risk 上限来自
// YAML，而不是 helper 内部默认值。
func TestHelperServerOptionsCarryJudgmentRiskLimits(t *testing.T) {
	cfg := config.Config{}
	cfg.Runtime.JudgmentRiskMaxSessions = 64
	cfg.Runtime.JudgmentRiskTTLHours = 12

	opts := helperServerOptions(cfg, helper.State{Capability: "cap"}, "/home/u", nil, nil, nil, false, nil)
	if opts.RiskMaxSessions != 64 {
		t.Fatalf("RiskMaxSessions = %d, want 64", opts.RiskMaxSessions)
	}
	if opts.RiskTTL != 12*time.Hour {
		t.Fatalf("RiskTTL = %v, want 12h", opts.RiskTTL)
	}
	if opts.Capability != "cap" {
		t.Fatalf("Capability = %q", opts.Capability)
	}
}

// TestManageInstallSkipsMissingProduct 验证 install 遇到未安装的产品 CLI
// （exit 127）时只跳过，不计入失败/退出码。
func TestManageInstallSkipsMissingProduct(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 127")
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Skipf("无法在本机构造 exit 127 错误: %v", err)
	}
	agentAdapter, ok := integration.DefaultAdapters().Get("openclaw")
	if !ok {
		t.Fatal("未注册 openclaw adapter")
	}
	if got := reportManageError("install", agentAdapter, "/home/u", exitErr); got != 0 {
		t.Fatalf("未安装产品不应计入失败，得到 %d", got)
	}
	// 其他安装错误仍然计数。
	if got := reportManageError("install", agentAdapter, "/home/u", errors.New("boom")); got != 1 {
		t.Fatalf("真实安装错误应计入失败，得到 %d", got)
	}
	// uninstall 保持原行为：即使产品不存在也按失败汇总。
	if got := reportManageError("uninstall", agentAdapter, "/home/u", exitErr); got != 1 {
		t.Fatalf("uninstall 不应复用 install 的跳过规则，得到 %d", got)
	}
}

func TestManagedUserHomeFollowsConfigNotProcessHome(t *testing.T) {
	user := filepath.Join(string(filepath.Separator), "Users", "kye")
	axivowDir := filepath.Join(user, ".axivow")
	cfg := &config.Config{}
	cfg.State.EventSpoolFile = filepath.Join(axivowDir, "events.jsonl")
	home, stateDir := managedUserHome(filepath.Join(axivowDir, "agent.yaml"), cfg, string(filepath.Separator))
	if home != user || stateDir != axivowDir {
		t.Fatalf("home=%q stateDir=%q，配置里的用户目录应覆盖进程 HOME", home, stateDir)
	}

	home, stateDir = managedUserHome(filepath.Join(axivowDir, "agent.yaml"), nil, string(filepath.Separator))
	if home != user || stateDir != axivowDir {
		t.Fatalf("配置不可读时 home=%q stateDir=%q，仍应按 --config 路径定位用户", home, stateDir)
	}

	machine := filepath.Join(string(filepath.Separator), "etc", "axivow", "agent.yaml")
	home, stateDir = managedUserHome(machine, nil, user)
	if home != user || stateDir != axivowDir {
		t.Fatalf("机器配置应回退进程 home，得到 home=%q stateDir=%q", home, stateDir)
	}
}
