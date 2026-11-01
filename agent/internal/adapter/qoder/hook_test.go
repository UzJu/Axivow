package qoder

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var allFixtures = []string{
	"session_start", "session_end", "user_prompt_submit",
	"pre_tool_use", "post_tool_use", "post_tool_use_failure",
	"permission_request", "permission_denied", "stop", "stop_failure",
	"subagent_start", "subagent_stop", "pre_compact", "post_compact",
	"notification", "config_change", "elicitation", "elicitation_result",
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hooks", name+".json"))
	if err != nil {
		t.Fatalf("读取夹具 %s 失败: %v", name, err)
	}
	return data
}

func loadFixture(t *testing.T, name string) HookEvent {
	t.Helper()
	e, err := parseHookEvent(readFixture(t, name))
	if err != nil {
		t.Fatalf("解析夹具 %s 失败: %v", name, err)
	}
	return e
}

func decodeOutput(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	if len(raw) == 0 {
		t.Fatal("期望有决策输出，实际 stdout 为空")
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("决策输出不是有效 JSON: %v (%s)", err, raw)
	}
	return out
}

func hookSpecific(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	hso, ok := out["hookSpecificOutput"].(map[string]any)
	if !ok {
		t.Fatalf("输出缺少 hookSpecificOutput 对象: %v", out)
	}
	return hso
}

func assertOnlyKeys(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	for k := range m {
		if !allowed[k] {
			t.Fatalf("输出包含非预期字段 %q: %v", k, m)
		}
	}
}

func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision, redacted json.RawMessage) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d, redacted); err != nil {
		t.Fatalf("writeDecision 返回错误: %v", err)
	}
	return buf.Bytes()
}

func TestNormalizeFixtures(t *testing.T) {
	known := map[string]bool{}
	for _, name := range runtime.KnownFieldNamesFor("qoder") {
		known[name] = true
	}
	for _, name := range allFixtures {
		e := loadFixture(t, name)
		normalized := normalize(e, International)
		if normalized.Product != "qoder" {
			t.Fatalf("%s 产品 ID = %q", name, normalized.Product)
		}
		if normalized.NativeEventName != e.HookEventName {
			t.Fatalf("%s 原生事件名 = %q", name, normalized.NativeEventName)
		}
		if normalized.NativeSessionID != e.SessionID {
			t.Fatalf("%s session id 未映射", name)
		}
		for field := range normalized.Fields {
			if !known[field] {
				t.Fatalf("%s 产生未声明字段 %q", name, field)
			}
		}
		if _, ok := normalized.Fields["transcript_path"]; ok {
			t.Fatalf("%s 不应把 transcript_path 放入字段", name)
		}
	}
}

func TestNormalizeNativeIDs(t *testing.T) {
	pre := normalize(loadFixture(t, "pre_tool_use"), International)
	if pre.NativeToolID != "toolu_qoder_1" {
		t.Fatalf("NativeToolID = %q", pre.NativeToolID)
	}
	sub := normalize(loadFixture(t, "subagent_start"), International)
	if sub.NativeAgentID != "agent_qoder_1" {
		t.Fatalf("NativeAgentID = %q", sub.NativeAgentID)
	}
	if _, ok := sub.Fields["agent_id"]; !ok {
		t.Fatal("agent_id 应进入字段")
	}
}

func TestNormalizePermissionDeniedReasonAlias(t *testing.T) {
	raw := []byte(`{"hook_event_name":"PermissionDenied","denial_reason":"blocked by sdk"}`)
	e, err := parseHookEvent(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	fields := normalize(e, International).Fields
	if fields["reason"] != "blocked by sdk" {
		t.Fatalf("denial_reason 未映射为 reason: %v", fields["reason"])
	}
}

func TestNormalizeExtraFieldsKept(t *testing.T) {
	raw := []byte(`{"hook_event_name":"Notification","message":"hi","future_field":{"a":1}}`)
	e, err := parseHookEvent(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if _, ok := e.Extra["future_field"]; !ok {
		t.Fatalf("未知字段未保留: %v", e.Extra)
	}
}

func TestPreToolUseDenyOutput(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")
	out := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略"}, nil))
	hso := hookSpecific(t, out)
	assertOnlyKeys(t, hso, "hookEventName", "permissionDecision", "permissionDecisionReason")
	if hso["hookEventName"] != "PreToolUse" || hso["permissionDecision"] != "deny" {
		t.Fatalf("deny 输出错误: %v", hso)
	}
	if hso["permissionDecisionReason"] != ruleexec.BrandReason("命中策略") {
		t.Fatalf("reason = %v", hso["permissionDecisionReason"])
	}
}

func TestPreToolUseAllowEmitsNothing(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")
	if got := writeDecisionJSON(t, e, runtime.Decision{}, nil); len(got) != 0 {
		t.Fatalf("放行应输出空，实际: %s", got)
	}
}

func TestPreToolUseRedactAllowsInApprovalFreeModes(t *testing.T) {
	for _, mode := range []string{"bypassPermissions", "acceptEdits", "bypass_permissions", "accept_edits"} {
		t.Run(mode, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = mode
			input := map[string]any{"command": `grep -rn "[已脱敏:api_key]" src/`}
			got := writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, redactedToolInput(input, "***"))
			hso := hookSpecific(t, decodeOutput(t, got))
			assertOnlyKeys(t, hso, "hookEventName", "permissionDecision", "updatedInput")
			if hso["permissionDecision"] != "allow" {
				t.Fatalf("应 allow: %v", hso)
			}
			updated, _ := hso["updatedInput"].(map[string]any)
			if updated["command"] != `grep -rn "***" src/` {
				t.Fatalf("updatedInput = %v", hso["updatedInput"])
			}
		})
	}
}

func TestPreToolUseRedactDowngradesWithoutAutoApproval(t *testing.T) {
	for _, mode := range []string{"default", ""} {
		t.Run("mode="+mode, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = mode
			hso := hookSpecific(t, decodeOutput(t,
				writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, json.RawMessage(`{"command":"ls"}`))))
			if hso["permissionDecision"] != "deny" {
				t.Fatalf("permission_mode=%q 时 redact 必须降级 deny: %v", mode, hso)
			}
			if _, ok := hso["updatedInput"]; ok {
				t.Fatal("降级 deny 不应输出 updatedInput")
			}
		})
	}
}

func TestPreToolUseRedactRejectsUnsafeInput(t *testing.T) {
	cases := []struct {
		name     string
		tool     string
		redacted json.RawMessage
		marker   string
	}{
		{"bash-missing-command", toolBash, json.RawMessage(`{"timeout_ms":1}`), "command"},
		{"bash-non-string", toolBash, json.RawMessage(`{"command":42}`), "command"},
		{"powershell-missing", toolPowerShell, json.RawMessage(`{"script":"ls"}`), "command"},
		{"non-object", "mcp__files__read", json.RawMessage(`["a"]`), "JSON 对象"},
		{"unserializable", "mcp__files__read", nil, "序列化"},
		{"missing-tool", "", json.RawMessage(`{"command":"ls"}`), "tool_name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = "bypassPermissions"
			e.ToolName = tc.tool
			hso := hookSpecific(t, decodeOutput(t,
				writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, tc.redacted)))
			if hso["permissionDecision"] != "deny" {
				t.Fatalf("应 deny: %v", hso)
			}
			if reason, _ := hso["permissionDecisionReason"].(string); !strings.Contains(reason, tc.marker) {
				t.Fatalf("reason 应包含 %q: %q", tc.marker, reason)
			}
		})
	}
}

func TestPreToolUseRedactAllowsMCPObjectRewrite(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")
	e.PermissionMode = "bypassPermissions"
	e.ToolName = "mcp__files__read"
	input := map[string]any{"path": "/tmp/[已脱敏:api_key]"}
	hso := hookSpecific(t, decodeOutput(t,
		writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, redactedToolInput(input, "***"))))
	if hso["permissionDecision"] != "allow" {
		t.Fatalf("MCP 对象改写应 allow: %v", hso)
	}
	got, _ := json.Marshal(hso["updatedInput"])
	if string(got) != `{"path":"/tmp/***"}` {
		t.Fatalf("updatedInput = %s", got)
	}
}

func TestPermissionRequestDenyOutput(t *testing.T) {
	e := loadFixture(t, "permission_request")
	out := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "不授权"}, nil))
	hso := hookSpecific(t, out)
	if hso["hookEventName"] != "PermissionRequest" {
		t.Fatalf("hookEventName = %v", hso["hookEventName"])
	}
	decision, _ := hso["decision"].(map[string]any)
	if decision["behavior"] != "deny" || decision["message"] != ruleexec.BrandReason("不授权") {
		t.Fatalf("decision = %v", decision)
	}
}

func TestUserPromptSubmitUsesDenyNotBlock(t *testing.T) {
	e := loadFixture(t, "user_prompt_submit")
	out := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "包含敏感信息"}, nil))
	if out["decision"] != "deny" {
		t.Fatalf("顶层 decision = %v，必须为 deny（block 在 Qoder 不阻断）", out["decision"])
	}
	if _, ok := out["hookSpecificOutput"]; ok {
		t.Fatalf("UserPromptSubmit 不应输出 hookSpecificOutput: %v", out)
	}
}

func TestObserveEventsEmitNothing(t *testing.T) {
	for _, name := range allFixtures {
		e := loadFixture(t, name)
		switch e.HookEventName {
		case "PreToolUse", "PermissionRequest", "UserPromptSubmit":
			continue
		}
		got := writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "x"}, json.RawMessage(`{"command":"ls"}`))
		if len(got) != 0 {
			t.Fatalf("%s 应只观察、输出为空，实际: %s", name, got)
		}
	}
}

func TestHandleHookDenyAndScrub(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	policy := runtime.Policy{
		Version: "v-test",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "rule-1", Event: "PreToolUse", Detector: "secret.api_key", Action: runtime.ActionDeny,
		}},
	}
	input := []byte(`{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"t1","permission_mode":"default","tool_input":{"command":"echo sk-abcdefghijklmnopqrstuvwxyz"}}`)
	var stdout bytes.Buffer
	if err := HandleHook(bytes.NewReader(input), &stdout, policy, spool, "inst-1", International); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != "" {
		t.Fatalf("未实机验证时不得输出 deny，实际 %q", stdout.String())
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatalf("读取 spool: %v", err)
	}
	if strings.Contains(string(data), "sk-abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("spool 泄漏密钥: %s", data)
	}
	if !strings.Contains(string(data), "_axivow_dlp") {
		t.Fatalf("spool 缺少 DLP 元数据: %s", data)
	}
	var foundDecision bool
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec runtime.EventRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("spool 行不是有效 JSON: %v", err)
		}
		if rec.AgentProduct != "qoder" {
			t.Fatalf("agent_product = %q", rec.AgentProduct)
		}
		if rec.NativeEventName == "AxivowPolicyDecision" {
			foundDecision = true
			if rec.Fields["execution_status"] != "not_applied" {
				t.Fatalf("execution_status = %v", rec.Fields["execution_status"])
			}
		}
	}
	if !foundDecision {
		t.Fatal("spool 缺少策略决定事件")
	}
}

func TestHandleHookParseFailureRecordsGap(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	var stdout bytes.Buffer
	err := HandleHook(strings.NewReader("{not json"), &stdout, runtime.Policy{}, spool, "inst-1", International)
	if err == nil {
		t.Fatal("畸形输入应返回错误")
	}
	if stdout.Len() != 0 {
		t.Fatalf("畸形输入 stdout 必须为空，实际: %s", stdout.String())
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatalf("读取 spool: %v", readErr)
	}
	if !strings.Contains(string(data), "AxivowCoverageGap") {
		t.Fatalf("未记录覆盖缺口: %s", data)
	}
}

func TestHandleHookOversizeRecordsGap(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	input := strings.Repeat("a", maxHookInput+1)
	var stdout bytes.Buffer
	err := HandleHook(strings.NewReader(input), &stdout, runtime.Policy{}, spool, "inst-1", International)
	if err == nil {
		t.Fatal("超限输入应返回错误")
	}
	if stdout.Len() != 0 {
		t.Fatalf("超限输入 stdout 必须为空")
	}
	data, _ := os.ReadFile(spool)
	if !strings.Contains(string(data), "oversize_hook_input") {
		t.Fatalf("未记录超限覆盖缺口: %s", data)
	}
}

func TestSessionIdentityFallback(t *testing.T) {
	e, _ := parseHookEvent([]byte(`{"hook_event_name":"Stop","transcript_path":"/tmp/t.jsonl"}`))
	id, source := sessionIdentity(e)
	if !strings.HasPrefix(id, "transcript-") || source != "synthetic" {
		t.Fatalf("transcript 回退 = %q/%q", id, source)
	}
	e2, _ := parseHookEvent([]byte(`{"hook_event_name":"Stop"}`))
	id2, source2 := sessionIdentity(e2)
	if !strings.HasPrefix(id2, "synthetic-") || source2 != "synthetic" {
		t.Fatalf("synthetic 回退 = %q/%q", id2, source2)
	}
}
