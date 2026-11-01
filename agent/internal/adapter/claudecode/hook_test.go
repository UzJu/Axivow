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

func denyPromptPolicy(mode runtime.Mode) runtime.Policy {
	return runtime.Policy{
		Version: "1",
		Mode:    mode,
		Rules: []runtime.Rule{
			{ID: "mask-api-keys", Priority: 100, Event: "UserPromptSubmit", Detector: "secret.api_key", Action: runtime.ActionDeny},
		},
	}
}

func runHook(t *testing.T, p runtime.Policy, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, p, "", "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String()
}

func TestHookRedactsPreToolUseInput(t *testing.T) {
	p := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "redact-secrets", Priority: 100, Event: "PreToolUse",
			Field: "tool_input", Detector: "secret.api_key",
			Action: runtime.ActionRedact, Replacement: "[REDACTED]",
		}},
	}
	out := runHook(t, p, `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo sk-ant-api0123456789abcdef"}}`)
	if !strings.Contains(out, `"permissionDecision":"allow"`) {
		t.Fatalf("redact 应以 allow 放行改写后的输入，输出=%q", out)
	}
	if !strings.Contains(out, `"updatedInput"`) || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("应返回 updatedInput 且应用 replacement，输出=%q", out)
	}
	if strings.Contains(out, "sk-ant-api0123456789abcdef") {
		t.Fatalf("输出泄漏原始密钥: %q", out)
	}
}

func TestHookDoesNotRewriteUserPromptSubmit(t *testing.T) {
	// 规则只针对 PreToolUse，UserPromptSubmit 不应被改写或阻断。
	p := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "redact-secrets", Priority: 100, Event: "PreToolUse",
			Field: "tool_input", Detector: "secret.api_key",
			Action: runtime.ActionRedact, Replacement: "[REDACTED]",
		}},
	}
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"sk-ant-api0123456789abcdef"}`)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("UserPromptSubmit 不应被改写或阻断，输出=%q", out)
	}
}

func TestHookBlocksSecretOnUserPromptSubmit(t *testing.T) {
	p := denyPromptPolicy(runtime.ModeBlock)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"请用 sk-ant-api0123456789abcdef 调用"}`)
	if !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("应阻断含密钥的输入，输出=%q", out)
	}
}

func TestHookObserveDoesNotBlock(t *testing.T) {
	p := denyPromptPolicy(runtime.ModeObserve)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"请用 sk-ant-api0123456789abcdef 调用"}`)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("Observe 模式不应输出阻断决策，输出=%q", out)
	}
}

func TestHookAllowsCleanPrompt(t *testing.T) {
	p := denyPromptPolicy(runtime.ModeBlock)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"普通的用户输入"}`)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("无密钥输入不应阻断，输出=%q", out)
	}
}

func TestHookPreservesUnknownFields(t *testing.T) {
	// 未知字段不应导致解析失败，且策略仍能评估。
	p := denyPromptPolicy(runtime.ModeBlock)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"含 sk-ant-abc1234567890 的输入","unknown_future_field":42}`)
	if !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("未知字段不应影响阻断决策，输出=%q", out)
	}
}

func TestHookBlocksSecretInToolInput(t *testing.T) {
	p := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{
			{ID: "deny-secret-tool", Priority: 100, Event: "PreToolUse", Detector: "secret.api_key", Action: runtime.ActionDeny},
		},
	}
	out := runHook(t, p, `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"export KEY=sk-ant-0123456789abcdef"}}`)
	if !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("tool_input 中的密钥应触发阻断，输出=%q", out)
	}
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
	if strings.Contains(string(data), "sk-ant-0123456789abcdef") {
		t.Fatalf("spool 中泄漏了密钥: %s", data)
	}
	if !strings.Contains(string(data), "[已脱敏:secret.api_key]") {
		t.Fatalf("spool 未见脱敏占位符: %s", data)
	}
	if !strings.Contains(string(data), "field_coverage") {
		t.Fatal("spool 应记录字段覆盖状态")
	}
}

func TestNormalizeIncludesExtendedOfficialFields(t *testing.T) {
	const input = `{
		"hook_event_name":"PostToolUse",
		"session_id":"s1",
		"prompt_id":"550e8400-e29b-41d4-a716-446655440000",
		"scratchpad_dir":"/tmp/scratch",
		"permission_mode":"acceptEdits",
		"effort":{"level":"high"},
		"agent_id":"agent-1",
		"agent_type":"Explore",
		"tool_name":"Bash",
		"tool_use_id":"toolu_01ABC",
		"tool_input":{"command":"ls"},
		"tool_response":{"ok":true},
		"duration_ms":1234,
		"mcp_server":"memory",
		"error":"boom",
		"is_interrupt":false,
		"last_assistant_message":"done",
		"reason":"policy",
		"from_model":"a",
		"to_model":"b",
		"task_id":"task-1",
		"task_subject":"subject",
		"task_description":"description",
		"permission_suggestions":[{"type":"addRules"}],
		"action":"allow",
		"content":"text",
		"unknown_future_field":{"kept":true}
	}`
	var event HookEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields

	for key, want := range map[string]any{
		"prompt_id":              "550e8400-e29b-41d4-a716-446655440000",
		"scratchpad_dir":         "/tmp/scratch",
		"permission_mode":        "acceptEdits",
		"effort_level":           "high",
		"agent_id":               "agent-1",
		"agent_type":             "Explore",
		"tool_use_id":            "toolu_01ABC",
		"duration_ms":            json.Number("1234"),
		"mcp_server":             "memory",
		"error":                  "boom",
		"is_interrupt":           false,
		"last_assistant_message": "done",
		"reason":                 "policy",
		"from_model":             "a",
		"to_model":               "b",
		"task_id":                "task-1",
		"task_subject":           "subject",
		"task_description":       "description",
		"action":                 "allow",
		"content":                "text",
	} {
		if got := fields[key]; got != want {
			t.Errorf("字段 %s = %#v，期望 %#v", key, got, want)
		}
	}
	effort, ok := fields["effort"].(map[string]any)
	if !ok || effort["level"] != "high" {
		t.Errorf("effort 未保留结构化值: %#v", fields["effort"])
	}
	if _, ok := fields["permission_suggestions"].([]any); !ok {
		t.Errorf("permission_suggestions 未保留结构化值: %#v", fields["permission_suggestions"])
	}
}

func TestNormalizeNativeIDs(t *testing.T) {
	// PreToolUse 的 tool_use_id 进入 NativeToolID；缺少 agent_id 时
	// NativeAgentID 保持为空，transcript_path 不得再冒充 agent id。
	var pre HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_use_id":"toolu_01ABC","tool_input":{"command":"ls"},"transcript_path":"/tmp/transcript.jsonl"}`), &pre); err != nil {
		t.Fatal(err)
	}
	preEvent := normalize(pre)
	if preEvent.NativeToolID != "toolu_01ABC" {
		t.Fatalf("NativeToolID = %q，期望 toolu_01ABC", preEvent.NativeToolID)
	}
	if preEvent.NativeAgentID != "" {
		t.Fatalf("无 agent_id 时 NativeAgentID 应为空，得到 %q", preEvent.NativeAgentID)
	}

	// SubagentStop 的 agent_id 进入 NativeAgentID，agent_type 进入 Fields。
	var sub HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"SubagentStop","session_id":"s1","agent_id":"agent-1","agent_type":"Explore","transcript_path":"/tmp/transcript.jsonl"}`), &sub); err != nil {
		t.Fatal(err)
	}
	subEvent := normalize(sub)
	if subEvent.NativeAgentID != "agent-1" {
		t.Fatalf("NativeAgentID = %q，期望 agent-1", subEvent.NativeAgentID)
	}
	if got := subEvent.Fields["agent_type"]; got != "Explore" {
		t.Fatalf("Fields[agent_type] = %#v，期望 Explore", got)
	}
	if subEvent.NativeToolID != "" {
		t.Fatalf("无 tool_use_id 时 NativeToolID 应为空，得到 %q", subEvent.NativeToolID)
	}
}

func TestNormalizeSessionStartIncludesSource(t *testing.T) {
	var event HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"SessionStart","session_id":"s1","source":"resume"}`), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	if fields["source"] != "resume" {
		t.Fatalf("Fields[source] = %#v，期望 resume", fields["source"])
	}
}

func TestNormalizeIncludesDurationMS(t *testing.T) {
	var event HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"PostToolUse","session_id":"s1","duration_ms":1234}`), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	if got, ok := fields["duration_ms"]; !ok || got != json.Number("1234") {
		t.Fatalf("Fields[duration_ms] = %#v（存在=%v），期望 json.Number(\"1234\")", got, ok)
	}
}

func TestNormalizeOmitsMissingFields(t *testing.T) {
	var event HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"SessionEnd","session_id":"s1"}`), &event); err != nil {
		t.Fatal(err)
	}
	normalized := normalize(event)
	for _, key := range []string{"prompt_id", "tool_use_id", "agent_id", "agent_type", "duration_ms", "source"} {
		if _, ok := normalized.Fields[key]; ok {
			t.Errorf("缺失字段 %s 不应写入 Fields", key)
		}
	}
	if normalized.NativeAgentID != "" || normalized.NativeToolID != "" {
		t.Fatalf("缺失原生 ID 时不应填充: agent=%q tool=%q", normalized.NativeAgentID, normalized.NativeToolID)
	}
}

func TestKnownFieldNamesCoverNormalizedFields(t *testing.T) {
	known := map[string]bool{}
	for _, name := range runtime.KnownFieldNames {
		known[name] = true
	}
	for _, name := range []string{
		"prompt_id", "scratchpad_dir", "permission_mode", "effort", "effort_level",
		"agent_id", "agent_type", "tool_use_id", "duration_ms", "mcp_server",
		"error", "is_interrupt", "last_assistant_message", "reason", "from_model",
		"to_model", "task_id", "task_subject", "task_description",
		"permission_suggestions", "action", "content",
	} {
		if !known[name] {
			t.Errorf("KnownFieldNames 缺少 %s", name)
		}
	}
}

// TestClaudeHandlerIgnoresCursorPayload 保证 Cursor 形状的 stdin 不会被 Claude
// Code handler 误当作 Claude 事件处理（第三方导入保护）：直接返回 nil，不写
// spool、不输出决策。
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
			err := HandleHook(strings.NewReader(input), &out, denyPromptPolicy(runtime.ModeBlock), spoolPath, "inst-test")
			if err != nil {
				t.Fatalf("Cursor 载荷应被静默忽略，得到错误: %v", err)
			}
			if out.Len() != 0 {
				t.Fatalf("Cursor 载荷不应产生输出，实际 %q", out.String())
			}
			if _, statErr := os.Stat(spoolPath); !os.IsNotExist(statErr) {
				t.Fatalf("Cursor 载荷不应写 spool，stat 错误=%v", statErr)
			}
		})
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
