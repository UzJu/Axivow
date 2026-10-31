package kilocode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidJSONAndOversizeFailClosedForParsingButOpenForExecution(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		reason  string
	}{
		{name: "malformed", fixture: "malformed.json", reason: gapReasonUnparseable},
		{name: "oversize", fixture: "oversize.json", reason: gapReasonOversize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, tc.fixture), spool)
			if err != nil {
				t.Fatalf("解析失败必须 fail-open 返回 nil，得到 %v", err)
			}
			if out != "" {
				t.Fatalf("解析失败不得写决策，stdout = %q", out)
			}
			records := readSpoolRecords(t, spool)
			if len(records) != 1 {
				t.Fatalf("应只写一条覆盖缺口，实际 %d 条: %+v", len(records), records)
			}
			gap := records[0]
			if gap.NativeEventName != coverageGapEventName {
				t.Fatalf("事件名 = %q", gap.NativeEventName)
			}
			if gap.Fields["reason"] != tc.reason {
				t.Fatalf("gap reason = %v，期望 %s", gap.Fields["reason"], tc.reason)
			}
			if gap.Raw != nil {
				t.Fatal("覆盖缺口不得保存原始载荷")
			}
			if detail, _ := gap.Fields["detail"].(string); detail == "" {
				t.Fatal("gap detail 应说明原因")
			}
		})
	}
}

func TestHandleHookRecordsScrubbedEventAndDecision(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloRedactPolicy(eventToolBefore, "tool_input"), readFixture(t, "tool_before.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "redact" {
		t.Fatalf("决策 = %v", decision)
	}
	if decision["rule_id"] != "redact-kilo-secret" {
		t.Fatalf("rule_id = %v", decision["rule_id"])
	}
	args, ok := decision["args"].(map[string]any)
	if !ok {
		t.Fatalf("redact 决策必须返回完整 args: %v", decision["args"])
	}
	command, _ := args["command"].(string)
	if !strings.Contains(command, "[REDACTED]") {
		t.Fatalf("args 未应用替换: %v", args)
	}
	if strings.Contains(out, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("stdout 泄漏 secret: %s", out)
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写两条记录（事件 + 决策），实际 %d: %+v", len(records), records)
	}
	observed := mustFindEvent(t, records, eventToolBefore)
	if observed.Raw != nil {
		t.Fatal("Kilo 事件记录不得保留原始载荷")
	}
	if observed.AgentProduct != productID || observed.ProductVersion != fixtureVersion {
		t.Fatalf("产品/版本 = %q/%q", observed.AgentProduct, observed.ProductVersion)
	}
	if observed.NativeSessionID != fixtureSessionID || observed.NativeToolID != fixtureToolCall {
		t.Fatalf("原生 ID = %q/%q", observed.NativeSessionID, observed.NativeToolID)
	}
	if observed.NativeSchemaVersion != fixtureSchema || observed.SessionSource != "native" {
		t.Fatalf("schema/session source = %q/%q", observed.NativeSchemaVersion, observed.SessionSource)
	}
	if observed.Fields[dlpMetadataField] == nil {
		t.Fatal("观测事件缺少 _axivow_dlp")
	}
	blob := string(mustMarshal(t, observed.Fields))
	if strings.Contains(blob, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("spool 观测事件泄漏 secret: %s", blob)
	}
	policyDecision := mustFindEvent(t, records, policyDecisionEventName)
	if policyDecision.Fields["action"] != "redacted" || policyDecision.Fields["execution_status"] != "emitted_redact" {
		t.Fatalf("决策标签 = %v", policyDecision.Fields)
	}
	if policyDecision.Fields["target_event_id"] != observed.EventID {
		t.Fatalf("决策未关联观测事件: %v", policyDecision.Fields["target_event_id"])
	}
}

func TestHandleHookDenyWritesDecisionAndDoesNotClaimEnforced(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloDenyPolicy(eventToolBefore), readFixture(t, "tool_before.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "deny" {
		t.Fatalf("决策 = %v", decision)
	}
	reason, _ := decision["reason"].(string)
	if !strings.Contains(reason, "deny-kilo-secret") {
		t.Fatalf("reason 应含规则 ID: %q", reason)
	}
	if strings.Contains(reason, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("reason 不得包含命中 secret: %q", reason)
	}
	records := readSpoolRecords(t, spool)
	policyDecision := mustFindEvent(t, records, policyDecisionEventName)
	if policyDecision.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("execution_status = %v", policyDecision.Fields["execution_status"])
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), "enforced") {
		t.Fatalf("Kilo 不得声称 enforced: %s", data)
	}
}

func TestHandleHookRedactAfterReturnsFullScrubbedOutput(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	// 策略同时包含自定义 test.kilosecret 与内置 credential.password：夹具中的
	// OPENAI_API_KEY 与 DB_PASSWORD 都必须被替换。
	out, err := runKiloHook(t, kiloRedactOutputPolicy(eventToolAfter, "tool_response"), readFixture(t, "tool_after.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "redact" {
		t.Fatalf("决策 = %v", decision)
	}
	output, ok := decision["output"].(map[string]any)
	if !ok {
		t.Fatalf("redact 决策必须返回完整 output: %v", decision["output"])
	}
	text, _ := output["output"].(string)
	if !strings.Contains(text, "[REDACTED]") {
		t.Fatalf("output 未应用替换: %v", output)
	}
	for _, leaked := range []string{"AXIVOW-TEST-SECRET-ALPHA", "hunter2-example"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("stdout 泄漏 %s", leaked)
		}
	}
	policyDecision := mustFindEvent(t, readSpoolRecords(t, spool), policyDecisionEventName)
	if policyDecision.Fields["execution_status"] != "emitted_redact" {
		t.Fatalf("execution_status = %v", policyDecision.Fields["execution_status"])
	}
}

func TestHandleHookRedactAfterSkipsMCPShape(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventToolAfter,
		"session_id":     "ses_mcp",
		"call_id":        "call_mcp",
		"tool":           "mcp__acme__lookup",
		"args":           map[string]any{"command": "lookup --token AXIVOW-TEST-SECRET-ALPHA"},
		"output":         map[string]any{"content": []any{map[string]any{"type": "text", "text": "raw mcp body"}}},
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
		"diagnostics": map[string]any{
			"observe_dropped": 0, "fallback_failures": 0, "after_shape_skipped": 2,
		},
	}
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	// 规则不限定 Field：secret 命中 tool_input，但 after 的 MCP 形状不可改写。
	policy := kiloRedactPolicy(eventToolAfter, "")
	out, err := runKiloHook(t, policy, mustMarshal(t, payload), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "allow" {
		t.Fatalf("MCP 形状必须跳过改写并放行: %v", decision)
	}
	records := readSpoolRecords(t, spool)
	policyDecision := mustFindEvent(t, records, policyDecisionEventName)
	if policyDecision.Fields["action"] != "would_redact" || policyDecision.Fields["execution_status"] != "not_applied" {
		t.Fatalf("未执行的改写不得标记已生效: %v", policyDecision.Fields)
	}
	gap := mustFindEvent(t, records, coverageGapEventName)
	if gap.Fields["reason"] != gapReasonAfterShapeSkipped {
		t.Fatalf("gap reason = %v", gap.Fields["reason"])
	}
	observed := mustFindEvent(t, records, eventToolAfter)
	if gap.Fields["target_event_id"] != observed.EventID {
		t.Fatalf("覆盖缺口未关联观测事件: %v", gap.Fields["target_event_id"])
	}
	if gap.Fields["tool_name"] != "mcp__acme__lookup" {
		t.Fatalf("gap tool_name = %v", gap.Fields["tool_name"])
	}
	if gap.Fields["native_session_id"] != "ses_mcp" || gap.NativeSessionID != "ses_mcp" {
		t.Fatalf("gap session = %v/%q", gap.Fields["native_session_id"], gap.NativeSessionID)
	}
	if gap.SessionSource != "native" {
		t.Fatalf("gap session source = %q", gap.SessionSource)
	}
	if got := fmt.Sprint(gap.Fields["after_shape_skipped"]); got != "3" {
		t.Fatalf("after_shape_skipped = %v，期望 插件计数 2 + 本次 1 = 3", gap.Fields["after_shape_skipped"])
	}
	blob := string(mustMarshal(t, observed.Fields))
	if strings.Contains(blob, "raw mcp body") || strings.Contains(blob, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("MCP 原始正文或 secret 泄漏: %s", blob)
	}
}

func TestHandleHookObserveEventWritesNoDecision(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "chat_message.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("观察型事件不得写决策: %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("观察型事件只写一条记录，实际 %d: %+v", len(records), records)
	}
	if records[0].NativeEventName != eventChatMessage {
		t.Fatalf("事件名 = %q", records[0].NativeEventName)
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), "data:image/png") || strings.Contains(string(data), "QUJDREVGR0hJSktMTU5PUA==") {
		t.Fatalf("spool 泄漏附件 data URL: %s", data)
	}
	if strings.Contains(string(data), "sk-test-FAKE-CHAT-000000000000") {
		t.Fatalf("spool 泄漏 prompt secret: %s", data)
	}
}

// TestHandleHookRecordsSyntheticSession 断言无 session_id 的事件使用 instanceID
// 派生的 synthetic session 写入 spool。
func TestHandleHookRecordsSyntheticSession(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "plugin_loaded.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	observed := mustFindEvent(t, readSpoolRecords(t, spool), eventPluginLoaded)
	if !strings.HasPrefix(observed.NativeSessionID, "synthetic-") {
		t.Fatalf("NativeSessionID = %q", observed.NativeSessionID)
	}
	if observed.SessionSource != "synthetic" {
		t.Fatalf("SessionSource = %q", observed.SessionSource)
	}
}

func TestHandleHookDropsNonAllowlistedBusEvent(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          "event.session.idle",
		"session_id":     "ses_idle",
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
		"diagnostics":    map[string]any{"observe_dropped": 0, "fallback_failures": 0},
	}
	out, err := runKiloHook(t, kiloObservePolicy(), mustMarshal(t, payload), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("未注册事件不得写决策: %q", out)
	}
	if data, readErr := os.ReadFile(spool); readErr == nil && len(data) > 0 {
		t.Fatalf("未注册事件不得写 spool: %s", data)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.DroppedEvents < 1 {
		t.Fatalf("dropped_events = %d，期望至少 1", heartbeat.DroppedEvents)
	}
}
