package claudecode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func runHook(t *testing.T, p runtime.Policy, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, p, "", "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String()
}

func TestHookSpoolContainsNoSecrets(t *testing.T) {
	dir := t.TempDir()
	spool := dir + "/events.jsonl"
	p := runtime.DefaultObservePolicy()
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"export KEY=sk-ant-0123456789abcdef"}}`), &out, p, spool, "inst-test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	// 策略未启用 captureOriginal 时不得保存命中原文样本（与 backend
	// DefaultSensitiveSection capture=false 一致）：事件字段与 raw 正文
	// 必须完全脱敏，元数据里也不能出现 original。
	scrubbed := spoolWithoutDLPSamples(t, spool)
	if strings.Contains(scrubbed, "sk-ant-0123456789abcdef") {
		t.Fatalf("spool 正文中泄漏了密钥: %s", scrubbed)
	}
	if strings.Contains(string(data), `"original"`) {
		t.Fatalf("未启用 captureOriginal 时不应保存命中原文: %s", data)
	}
	if !strings.Contains(string(data), "[已脱敏:secret.api_key]") {
		t.Fatalf("spool 未见脱敏占位符: %s", data)
	}
	if !strings.Contains(string(data), "field_coverage") {
		t.Fatal("spool 应记录字段覆盖状态")
	}
}

// TestClaudeHandlerIgnoresCursorPayload 保证 Cursor 形状的 stdin 不会被 Claude
// Code handler 误当作 Claude 事件处理（第三方导入保护）：不输出决策，但写入
// 一条 AxivowCoverageGap，避免第三方载荷被静默忽略。
func TestClaudeHandlerIgnoresCursorPayload(t *testing.T) {
	cases := map[string]string{
		"cursor-version":  `{"cursor_version":"3.2.16","hook_event_name":"preToolUse","tool_name":"Shell","tool_input":{"command":"echo sk-ant-0123456789abcdef"}}`,
		"conversation-id": `{"conversation_id":"conv-1","hook_event_name":"userPromptSubmit","prompt":"sk-ant-0123456789abcdef"}`,
		"both":            `{"cursor_version":"3.2.16","conversation_id":"conv-1","generation_id":"gen-1","hook_event_name":"preToolUse"}`,
		// sessionStart/sessionEnd 同时带 session_id 与 cursor_version；cursor_version
		// 是 Cursor 独有字段，仍必须识别为 Cursor 形状。
		"cursor-version-with-session-id": `{"cursor_version":"3.2.16","session_id":"cursor-session-1","hook_event_name":"sessionStart"}`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
			var out bytes.Buffer
			err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spoolPath, "inst-test")
			if err != nil {
				t.Fatalf("Cursor 载荷应被静默忽略，得到错误: %v", err)
			}
			if out.Len() != 0 {
				t.Fatalf("Cursor 载荷不应产生输出，实际 %q", out.String())
			}
			records, _, err := runtime.ReadEventRecords(spoolPath, 0)
			if err != nil {
				t.Fatalf("读取 spool 失败: %v", err)
			}
			if len(records) != 1 {
				t.Fatalf("Cursor 载荷应写入一条覆盖缺口，实际 %d 条", len(records))
			}
			gap := records[0]
			if gap.NativeEventName != runtime.CoverageGapEventName || gap.Fields["reason"] != "third_party_payload_ignored" {
				t.Fatalf("覆盖缺口事件不符: %+v", gap)
			}
			// detail 不得包含载荷原文。
			if strings.Contains(gap.Fields["detail"].(string), "sk-ant-") || strings.Contains(gap.Fields["detail"].(string), "cursor_version") {
				t.Fatalf("缺口 detail 泄漏载荷: %+v", gap.Fields)
			}
		})
	}
}

// spoolPath 为空时第三方载荷直接跳过，不产生任何文件或错误。
func TestClaudeHandlerIgnoresCursorPayloadWithoutSpool(t *testing.T) {
	var out bytes.Buffer
	input := `{"cursor_version":"3.2.16","hook_event_name":"preToolUse"}`
	if err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), "", "inst-test"); err != nil {
		t.Fatalf("空 spool 路径不应报错: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("Cursor 载荷不应产生输出，实际 %q", out.String())
	}
}

// TestClaudeHandlerProcessesRealClaudePayload 保证真实 Claude Code 载荷（带
// session_id、没有 Cursor 独有字段）不会被误跳过。
func TestClaudeHandlerProcessesRealClaudePayload(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"clean prompt"}`
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spoolPath, "inst-test"); err != nil {
		t.Fatalf("真实 Claude 载荷应正常处理: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("Observe 模式不应输出决策，实际 %q", out.String())
	}
	if _, statErr := os.Stat(spoolPath); statErr != nil {
		t.Fatalf("真实 Claude 载荷应写入 spool: %v", statErr)
	}
}

// TestIsCursorPayloadMatchesAllCursorFixtures 直接遍历 Cursor adapter 的全部
// 21 个官方事件夹具：包括同时带 session_id 与 cursor_version 的
// sessionStart/sessionEnd，guard 必须全部识别为 Cursor 形状。
func TestIsCursorPayloadMatchesAllCursorFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "cursor", "testdata", "hooks", "*.json"))
	if err != nil {
		t.Fatalf("查找 Cursor 夹具失败: %v", err)
	}
	if len(paths) != 21 {
		t.Fatalf("Cursor 夹具数 = %d，期望 21 个", len(paths))
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取夹具 %s 失败: %v", path, err)
		}
		if !isCursorPayload(data) {
			t.Errorf("夹具 %s 未被识别为 Cursor 载荷", filepath.Base(path))
		}
	}
}

// TestIsCursorPayloadRejectsClaudePayload 用真实 Claude Code 形状（session_id，
// 无 cursor_version/conversation_id）确认 guard 不误伤。
func TestIsCursorPayloadRejectsClaudePayload(t *testing.T) {
	cases := map[string]string{
		"claude-pretooluse": `{"hook_event_name":"PreToolUse","session_id":"s1","transcript_path":"/tmp/t.jsonl","tool_name":"Bash","tool_input":{"command":"ls"}}`,
		"claude-userprompt": `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"hi"}`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if isCursorPayload([]byte(input)) {
				t.Fatalf("真实 Claude 载荷被误判为 Cursor: %s", input)
			}
		})
	}
}

// TestWriteDecisionPermissionRequest 覆盖 M1 的 PermissionRequest 输出契约：
// 只输出 hookSpecificOutput.decision.behavior=deny + message，不输出顶层
// decision，也不伪造 allow。
func TestWriteDecisionPermissionRequest(t *testing.T) {
	e := HookEvent{HookEventName: "PermissionRequest", SessionID: "s1"}
	var out bytes.Buffer
	if err := writeDecision(&out, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "policy rule matched: deny-permission"}); err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("输出不是合法 JSON: %q", out.String())
	}
	if _, exists := parsed["decision"]; exists {
		t.Fatalf("PermissionRequest 不得输出顶层 decision: %s", out.String())
	}
	specific, ok := parsed["hookSpecificOutput"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 hookSpecificOutput: %s", out.String())
	}
	if specific["hookEventName"] != "PermissionRequest" {
		t.Fatalf("hookEventName = %v", specific["hookEventName"])
	}
	if _, exists := specific["permissionDecision"]; exists {
		t.Fatalf("PermissionRequest 不得输出 permissionDecision: %s", out.String())
	}
	decision, ok := specific["decision"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 decision.behavior: %s", out.String())
	}
	if decision["behavior"] != "deny" {
		t.Fatalf("behavior = %v，期望 deny", decision["behavior"])
	}
	if decision["message"] != "Axivow Security blocked: policy rule matched: deny-permission" {
		t.Fatalf("message = %v", decision["message"])
	}
	if parsed["systemMessage"] != "Axivow Security blocked: policy rule matched: deny-permission" {
		t.Fatalf("systemMessage = %v", parsed["systemMessage"])
	}
}

// TestWriteDecisionBlockEvents 覆盖 ConfigChange/PostToolBatch 的顶层
// decision:"block" 输出，以及未知事件不输出任何决策。
func TestWriteDecisionBlockEvents(t *testing.T) {
	for _, event := range []string{"ConfigChange", "PostToolBatch"} {
		t.Run(event, func(t *testing.T) {
			var out bytes.Buffer
			if err := writeDecision(&out, HookEvent{HookEventName: event}, runtime.Decision{Action: runtime.ActionDeny, Reason: "policy rule matched: " + event}); err != nil {
				t.Fatal(err)
			}
			want := `{"decision":"block","reason":"Axivow Security blocked: policy rule matched: ` + event + `","systemMessage":"Axivow Security blocked: policy rule matched: ` + event + `"}` + "\n"
			if out.String() != want {
				t.Fatalf("输出 = %q，期望 %q", out.String(), want)
			}
		})
	}

	var unknown bytes.Buffer
	if err := writeDecision(&unknown, HookEvent{HookEventName: "PostToolUse"}, runtime.Decision{Action: runtime.ActionDeny, Reason: "r"}); err != nil {
		t.Fatal(err)
	}
	if unknown.Len() != 0 {
		t.Fatalf("未知事件不得输出决策，实际 %q", unknown.String())
	}
}

// TestWriteDecisionAllowEmitsNothing 覆盖 5 个同步事件在 allow 时不输出。
func TestWriteDecisionAllowEmitsNothing(t *testing.T) {
	for _, event := range []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest", "ConfigChange", "PostToolBatch"} {
		var out bytes.Buffer
		if err := writeDecision(&out, HookEvent{HookEventName: event}, runtime.Decision{}); err != nil {
			t.Fatal(err)
		}
		if out.Len() != 0 {
			t.Errorf("%s allow 时不应输出，实际 %q", event, out.String())
		}
	}
}

// runHookWithSpool 执行一次 Hook，返回 stdout 与 spool 中的事件记录。
func runHookWithSpool(t *testing.T, p runtime.Policy, input string) (string, []runtime.EventRecord) {
	t.Helper()
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, p, spoolPath, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	data, err := os.ReadFile(spoolPath)
	if err != nil {
		t.Fatalf("读取 spool: %v", err)
	}
	var records []runtime.EventRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var record runtime.EventRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("spool 行不是合法 JSON: %q: %v", line, err)
		}
		records = append(records, record)
	}
	return out.String(), records
}

func policyDecisionRecords(records []runtime.EventRecord) []runtime.EventRecord {
	var decisions []runtime.EventRecord
	for _, record := range records {
		if record.NativeEventName == "AxivowPolicyDecision" {
			decisions = append(decisions, record)
		}
	}
	return decisions
}

func TestHookSelfProtectionDeniesAxivowRemoval(t *testing.T) {
	input := `{"hook_event_name":"PreToolUse","session_id":"s1","cwd":"/Users/kye/work/proj","tool_name":"Bash","tool_input":{"command":"rm -rf ~/.axivow"}}`
	out, records := runHookWithSpool(t, runtime.DefaultObservePolicy(), input)
	if !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("自保护应输出 deny，实际 %q", out)
	}
	decisions := policyDecisionRecords(records)
	if len(decisions) != 1 {
		t.Fatalf("决策事件数 = %d，期望 1", len(decisions))
	}
	if decisions[0].Fields["rule_id"] != runtime.SelfProtectionRuleID {
		t.Fatalf("rule_id = %v，期望自保护", decisions[0].Fields["rule_id"])
	}
}

func TestHookAlertEvidencePreservesNativeCorrelation(t *testing.T) {
	input := `{"hook_event_name":"PreToolUse","session_id":"session-correlation","agent_id":"subagent-1","tool_use_id":"tool-call-1","cwd":"/workspace/demo","tool_name":"Bash","tool_input":{"command":"rm -rf /"}}`
	_, records := runHookWithSpool(t, runtime.DefaultObservePolicy(), input)
	if len(records) != 1 {
		t.Fatalf("expected one observation record, got %d", len(records))
	}
	record := records[0]
	if record.NativeSessionID != "session-correlation" || record.NativeToolID != "tool-call-1" || record.NativeAgentID != "subagent-1" {
		t.Fatalf("lost correlation: %+v", record)
	}
	if record.Fields["cwd"] != "/workspace/demo" {
		t.Fatalf("cwd missing: %+v", record.Fields)
	}
}

// spoolWithoutDLPSamples 读取 spool 并删除 `_axivow_dlp` 元数据后返回文本。
// 默认策略不启用 captureOriginal，字段与 raw 正文仍必须完全脱敏。
func spoolWithoutDLPSamples(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("spool 行不是有效 JSON: %v", err)
		}
		if fields, ok := record["fields"].(map[string]any); ok {
			delete(fields, "_axivow_dlp")
		}
		trimmed, err := json.Marshal(record)
		if err != nil {
			t.Fatalf("重新编码 spool 失败: %v", err)
		}
		out = append(out, string(trimmed))
	}
	return strings.Join(out, "\n")
}
