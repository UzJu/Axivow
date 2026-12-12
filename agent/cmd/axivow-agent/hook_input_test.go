package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestClientBudgetMSMapsProducts(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Codex.HookTimeoutSeconds = 10
	cfg.Integrations.Cursor.HookTimeoutSeconds = intPtr(20)
	cfg.Integrations.Kilocode.HookTimeoutMS = 1500
	cfg.Integrations.OpenClaw.HookTimeoutSeconds = 5
	cfg.Integrations.Hermes.HookTimeoutSeconds = 10
	cases := map[adapter.ProductID]int{
		"claude-code":     2000,
		"cline":           2000,
		"codex":           10000,
		"cursor":          20000,
		"kilocode":        1500,
		"openclaw":        5000,
		"hermes":          10000,
		"unknown-product": 2000,
	}
	for product, want := range cases {
		if got := clientBudgetMS(cfg, product, runtime.PolicyBundle{}); got != want {
			t.Errorf("clientBudgetMS(%q) = %d，期望 %d", product, got, want)
		}
		if got := hookBudget(cfg, product, runtime.PolicyBundle{}); got.WaitMS >= want {
			t.Errorf("%q WaitMS=%d 必须小于客户端预算 %d", product, got.WaitMS, want)
		}
	}
}

func TestFailClosedForOnlyKnownProducts(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.ClaudeCode.FailClosed = true
	cfg.Integrations.Hermes.FailClosed = true
	cfg.Integrations.Cursor.FailClosed = true
	cfg.Integrations.DeepSeekHarness.FailClosed = true
	for _, product := range []adapter.ProductID{"claude-code", "hermes", "cursor", "deepseek-harness"} {
		if !failClosedFor(cfg, product) {
			t.Errorf("%q 应启用 fail_closed", product)
		}
	}
	for _, product := range []adapter.ProductID{"codex", "kilocode", "openclaw", "qoder"} {
		if failClosedFor(cfg, product) {
			t.Errorf("%q 未显式配置时 fail_closed 必须为 false", product)
		}
	}
	if failClosedFor(nil, "hermes") {
		t.Fatal("nil 配置必须视为 fail_closed=false")
	}
}

func intPtr(v int) *int { return &v }

// helper 进程必须与 Hook CLI 使用同一份失败矩阵配置（fail_closed/offline/PID）。
func TestHelperFailureOptionsWiredFromConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Hermes.FailClosed = true
	cfg.Backend.Offline = true
	deferred := false
	cfg.Runtime.Hook.DeferPIDResolution = &deferred

	failClosed, offline, deferPID := helperFailureOptions(cfg, []adapter.ProductID{"hermes", "claude-code"})
	if !failClosed["hermes"] {
		t.Fatal("hermes 的 fail_closed=true 必须传入 helper")
	}
	if failClosed["claude-code"] {
		t.Fatal("未配置 fail_closed 的产品必须为 false")
	}
	if !offline {
		t.Fatal("backend.offline 必须传入 helper")
	}
	if deferPID == nil || *deferPID != false {
		t.Fatalf("DeferPIDResolution 指针必须原样传入，实际 %v", deferPID)
	}

	empty, emptyOffline, emptyDefer := helperFailureOptions(nil, []adapter.ProductID{"hermes"})
	if empty["hermes"] || emptyOffline || emptyDefer != nil {
		t.Fatalf("nil 配置必须 fail-open 且保留默认 PID 行为: %v %v %v", empty, emptyOffline, emptyDefer)
	}
}

// --- 超大输入 ---------------------------------------------------------------

func writeOversizeConfig(t *testing.T, offline, hermesFailClosed bool) (configPath, spoolPath string) {
	t.Helper()
	dir := t.TempDir()
	spoolPath = filepath.Join(dir, "events.jsonl")
	configPath = filepath.Join(dir, "agent.yaml")
	body := fmt.Sprintf(`backend:
  offline: %t
  endpoint: http://127.0.0.1:8000
  grpc_addr: 127.0.0.1:9443
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
integrations:
  hermes:
    enabled: true
    hook_timeout_seconds: 10
    fail_closed: %t
`, offline, filepath.Join(dir, "identity"), filepath.Join(dir, "policy.json"), spoolPath, hermesFailClosed)
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	return configPath, spoolPath
}

func writeBlockPolicy(t *testing.T, configPath string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(configPath), "policy.json")
	if err := os.WriteFile(path, []byte(`{"version":"v1","mode":"block"}`), 0o600); err != nil {
		t.Fatalf("写入测试策略: %v", err)
	}
}

func TestOversizeInputWithFailClosedWritesNativeDeny(t *testing.T) {
	configPath, spoolPath := writeOversizeConfig(t, false, true)
	writeBlockPolicy(t, configPath)
	out := captureStdout(t, func() {
		replaceStdin(t, bytes.Repeat([]byte("s"), maxHookInput+1))
		if code := runHookCommand([]string{"--agent", "hermes", "--event", "pre_tool_call", "--config", configPath}); code != 0 {
			t.Fatalf("fail_closed 超限输入应输出原生 deny 并退出 0，实际 %d", code)
		}
	})
	if !strings.Contains(out, "block") || !strings.Contains(out, "fail_closed") {
		t.Fatalf("fail_closed 超限输入必须输出原生 deny: %q", out)
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertDecision(t, records, "denied", string(helper.FailureInputUnchecked))
}

func TestOversizeInputObserveKeepsNoOpinion(t *testing.T) {
	configPath, spoolPath := writeOversizeConfig(t, false, false)
	writeBlockPolicy(t, configPath)
	out := captureStdout(t, func() {
		replaceStdin(t, bytes.Repeat([]byte("a"), maxHookInput+1))
		if code := runHookCommand([]string{"--agent", "hermes", "--event", "pre_tool_call", "--config", configPath}); code != 1 {
			t.Fatalf("observe/未配置 fail_closed 应保持 exit 1，实际 %d", code)
		}
	})
	if !strings.Contains(out, "{}") {
		t.Fatalf("未检查必须输出无意见 JSON，实际 %q", out)
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertGap(t, records, "hook_input_unchecked")
	for _, rec := range records {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			t.Fatalf("未检查不得伪装成决策: %+v", rec)
		}
	}
}

func TestClaudeCodeOversizeInputFailClosedWritesNativeDeny(t *testing.T) {
	dir := t.TempDir()
	spoolPath := filepath.Join(dir, "events.jsonl")
	configPath := filepath.Join(dir, "agent.yaml")
	body := fmt.Sprintf(`backend:
  offline: false
  endpoint: http://127.0.0.1:8000
  grpc_addr: 127.0.0.1:9443
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
integrations:
  claudecode:
    fail_closed: true
`, filepath.Join(dir, "identity"), filepath.Join(dir, "policy.json"), spoolPath)
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	writeBlockPolicy(t, configPath)
	out := captureStdout(t, func() {
		replaceStdin(t, bytes.Repeat([]byte("s"), maxHookInput+1))
		if code := runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath}); code != 0 {
			t.Fatalf("fail_closed 超限输入应输出原生 deny 并退出 0，实际 %d", code)
		}
	})
	if !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("Claude Code 超限输入必须输出 permissionDecision deny: %q", out)
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertDecision(t, records, "denied", string(helper.FailureInputUnchecked))
}

func assertDecision(t *testing.T, recs []runtime.EventRecord, action, trigger string) {
	t.Helper()
	for _, rec := range recs {
		if rec.NativeEventName != "AxivowPolicyDecision" {
			continue
		}
		if rec.Fields["action"] != action || rec.Fields["failure_trigger"] != trigger {
			t.Fatalf("决策字段错误: %+v", rec.Fields)
		}
		return
	}
	t.Fatalf("缺少决策记录 action=%s trigger=%s", action, trigger)
}

func assertGap(t *testing.T, recs []runtime.EventRecord, reason string) {
	t.Helper()
	for _, rec := range recs {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == reason {
			return
		}
	}
	t.Fatalf("缺少缺口记录 reason=%s: %+v", reason, recs)
}

// TestHookCLISlowHelperWithinBudgetAllows 是 200ms 倒挂的 CLI 端回归：helper
// 300ms 后才返回 allow，经 hook CLI 必须放行（不再被 200ms 误拒）。
func TestHookCLISlowHelperWithinBudgetAllows(t *testing.T) {
	configPath, spoolPath := writeOversizeConfig(t, false, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	saveTestHelperState(t, spoolPath, srv.URL)

	out := captureStdout(t, func() {
		replaceStdin(t, []byte(`{"hook_event_name":"pre_tool_call","session_id":"s1","tool_name":"terminal","tool_input":{"command":"echo hi"}}`))
		if code := runHookCommand([]string{"--agent", "hermes", "--event", "pre_tool_call", "--config", configPath}); code != 0 {
			t.Fatalf("慢 helper 在预算内必须成功，退出码 = %d", code)
		}
	})
	if strings.Contains(out, "block") || strings.Contains(out, "deny") {
		t.Fatalf("300ms 健康 helper 不得误拒: %q", out)
	}
}

// 不同 session 的超限拒绝不得被固定 target 合并。
func TestOversizeDeniesAcrossSessionsAreDistinct(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	policy := runtime.PolicyBundle{Runtime: runtime.Policy{Mode: runtime.ModeBlock, Status: runtime.PolicyStatusActive}}
	for _, session := range []string{"s1", "s2", "s3"} {
		out, code := oversizeDecision("hermes", "pre_tool_call", true, policy, false, spool, "inst", session, maxHookInput+1)
		if code != 0 || len(out) == 0 {
			t.Fatalf("%s 的超限拒绝必须输出原生 deny: code=%d out=%s", session, code, out)
		}
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	decisions := 0
	for _, rec := range records {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			decisions++
		}
	}
	if decisions != 3 {
		t.Fatalf("三个 session 应产生 3 条决策，实际 %d", decisions)
	}
}

func TestOversizeSessionIDExtractsPrefix(t *testing.T) {
	data := append([]byte(`{"hook_event_name":"pre_tool_call","session_id":"sess-42","tool_input":{"x":"`),
		bytes.Repeat([]byte("a"), 16)...)
	if got := oversizeSessionID(data); got != "sess-42" {
		t.Fatalf("session_id = %q，期望 sess-42", got)
	}
	if got := oversizeSessionID([]byte(`{"tool_input":{"x":"y"}}`)); got != "" {
		t.Fatalf("无会话字段应返回空，得到 %q", got)
	}
}
