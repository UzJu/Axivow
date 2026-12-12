package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// writeClaudeCodeConfig 写入带 Claude Code fail_closed 的最小配置。
func writeClaudeCodeConfig(t *testing.T, failClosed bool) (configPath, spoolPath string) {
	t.Helper()
	dir := t.TempDir()
	spoolPath = filepath.Join(dir, "events.jsonl")
	configPath = filepath.Join(dir, "agent.yaml")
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
    fail_closed: %t
`, filepath.Join(dir, "identity"), filepath.Join(dir, "policy.json"), spoolPath, failClosed)
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	return configPath, spoolPath
}

func readSpoolRecords(t *testing.T, spoolPath string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// 超过 1 MiB 的 Claude Code 观察事件（非同步控制点）必须截断超大字符串后仍
// 产生观察事件，并带截断标记与覆盖缺口；不得整条丢弃。
func TestOversizeObservationEventIsTruncatedAndObserved(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	big := strings.Repeat("y", 2<<20)
	payload := []byte(`{"hook_event_name":"PostToolUse","session_id":"s-trunc","tool_name":"Read","tool_response":{"stdout":"` + big + `"}}`)
	if len(payload) <= maxHookInput {
		t.Fatalf("测试载荷必须超过 1 MiB: %d", len(payload))
	}
	replaceStdin(t, payload)

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PostToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("观察事件超限后仍应成功，退出码 = %d", code)
	}
	if out != "" {
		t.Fatalf("观察事件不得写 stdout，实际 %q", out)
	}

	records := readSpoolRecords(t, spoolPath)
	var observed *runtime.EventRecord
	sawGap := false
	for i := range records {
		rec := &records[i]
		if rec.NativeEventName == "PostToolUse" {
			observed = rec
		}
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == "hook_input_oversize_truncated" {
			sawGap = true
		}
	}
	if observed == nil {
		t.Fatalf("超限观察事件不得整条丢弃，记录: %+v", records)
	}
	if !sawGap {
		t.Fatal("截断必须记录覆盖缺口 hook_input_oversize_truncated")
	}
	raw := string(observed.Raw)
	if len(raw) > maxObserveEventBytes {
		t.Fatalf("截断后事件大小 = %d，超过上限 %d", len(raw), maxObserveEventBytes)
	}
	if !strings.Contains(raw, observeTruncatedMarker) {
		t.Fatal("截断事件必须带截断标记字段")
	}
	if !strings.Contains(raw, "已截断") {
		t.Fatal("截断事件必须显式声明内容被截断")
	}
	if observed.NativeSessionID != "s-trunc" {
		t.Fatalf("观察事件会话 = %q", observed.NativeSessionID)
	}
}

// 同步控制点维持原 1 MiB 语义：未启用 fail_closed 时输出无意见并退出 1。
func TestOversizeSynchronousEventKeepsNoOpinion(t *testing.T) {
	configPath, spoolPath := writeClaudeCodeConfig(t, false)
	writeBlockPolicy(t, configPath)
	out := captureStdout(t, func() {
		replaceStdin(t, []byte(`{"hook_event_name":"PreToolUse","session_id":"s-sync","tool_input":{"command":"`+strings.Repeat("z", maxHookInput)+`"}}`))
		if code := runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath}); code != 1 {
			t.Fatalf("同步超限且未 fail_closed 应退出 1，实际 %d", code)
		}
	})
	if !strings.Contains(out, "{}") {
		t.Fatalf("同步超限未检查必须输出无意见，实际 %q", out)
	}
	records := readSpoolRecords(t, spoolPath)
	for _, rec := range records {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			t.Fatalf("未检查不得伪造决策: %+v", rec)
		}
	}
}

// block + fail_closed 下 Hook 输入解析失败必须输出 Claude Code 原生 deny 并
// exit 0（Claude Code 把非零退出当作非阻断）。
func TestParseFailureWithFailClosedWritesNativeDeny(t *testing.T) {
	configPath, spoolPath := writeClaudeCodeConfig(t, true)
	writeBlockPolicy(t, configPath)
	out := captureStdout(t, func() {
		replaceStdin(t, []byte(`{not valid json`))
		if code := runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath}); code != 0 {
			t.Fatalf("fail_closed 解析失败应输出原生 deny 并退出 0，实际 %d", code)
		}
	})
	if !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("缺少产品原生 deny: %q", out)
	}
	records := readSpoolRecords(t, spoolPath)
	sawGap := false
	for _, rec := range records {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == "hook_input_parse_failed" {
			sawGap = true
		}
	}
	if !sawGap {
		t.Fatal("解析失败拒绝必须记录 hook_input_parse_failed 缺口")
	}
}

// observe 模式（无 block 策略）下解析失败保持原行为：不输出 deny，退出 1。
func TestParseFailureObserveModeAllows(t *testing.T) {
	configPath, _ := writeClaudeCodeConfig(t, true)
	out := captureStdout(t, func() {
		replaceStdin(t, []byte(`{not valid json`))
		if code := runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath}); code != 1 {
			t.Fatalf("observe 模式解析失败保持退出 1，实际 %d", code)
		}
	})
	if strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("observe 模式不得输出 deny: %q", out)
	}
}

// fail_closed=false 时解析失败同样不升级为 deny。
func TestParseFailureWithoutFailClosedDoesNotDeny(t *testing.T) {
	configPath, _ := writeClaudeCodeConfig(t, false)
	writeBlockPolicy(t, configPath)
	out := captureStdout(t, func() {
		replaceStdin(t, []byte(`{not valid json`))
		if code := runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath}); code != 1 {
			t.Fatalf("未启用 fail_closed 应保持退出 1，实际 %d", code)
		}
	})
	if strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("未启用 fail_closed 不得输出 deny: %q", out)
	}
}
