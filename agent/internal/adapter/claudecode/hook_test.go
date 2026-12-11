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
	// 产品默认采集命中原文样本：样本只允许出现在 _axivow_dlp 元数据里，
	// 事件字段与 raw 正文必须完全脱敏。
	scrubbed := spoolWithoutDLPSamples(t, spool)
	if strings.Contains(scrubbed, "sk-ant-0123456789abcdef") {
		t.Fatalf("spool 正文中泄漏了密钥: %s", scrubbed)
	}
	if !strings.Contains(string(data), `"original":"sk-ant-0123456789abcdef"`) {
		t.Fatalf("默认应采集命中原文样本: %s", data)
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

// PostToolBatch 的 tool_calls 是该批次全部调用的官方输入；必须进入规范化
// 字段，Backend 才能在不解析产品原始载荷的前提下重建批次事实。
func TestNormalizePostToolBatchKeepsToolCalls(t *testing.T) {
	const input = `{
		"hook_event_name":"PostToolBatch",
		"session_id":"s1",
		"tool_calls":[
			{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a"},"tool_response":"ok"},
			{"tool_name":"Bash","tool_use_id":"toolu_2","tool_input":{"command":"ls"}}
		]
	}`
	var event HookEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	normalized := normalize(event)
	calls, ok := normalized.Fields["tool_calls"].([]any)
	if !ok || len(calls) != 2 {
		t.Fatalf("tool_calls = %#v，期望 2 个调用", normalized.Fields["tool_calls"])
	}
	first, ok := calls[0].(map[string]any)
	if !ok {
		t.Fatalf("tool_calls[0] = %#v", calls[0])
	}
	if first["tool_name"] != "Read" || first["tool_use_id"] != "toolu_1" || first["tool_response"] != "ok" {
		t.Fatalf("tool_calls[0] = %#v", first)
	}
	inputFields, ok := first["tool_input"].(map[string]any)
	if !ok || inputFields["file_path"] != "/tmp/a" {
		t.Fatalf("tool_calls[0].tool_input = %#v", first["tool_input"])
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

// TestNormalizeDirectoryAddedFields 固定 DirectoryAdded 的 directory/source：
// 该事件由 SDK register_repo_root control_request 触发，directory 不能在归一化
// 时被丢弃（此前只在 InstructionsLoaded/FileChanged 上采集）。
func TestNormalizeDirectoryAddedFields(t *testing.T) {
	var event HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"DirectoryAdded","session_id":"s1","directory":"/repo/added","source":"register_repo_root"}`), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	if fields["directory"] != "/repo/added" {
		t.Fatalf("Fields[directory] = %#v，期望 /repo/added", fields["directory"])
	}
	if fields["source"] != "register_repo_root" {
		t.Fatalf("Fields[source] = %#v，期望 register_repo_root", fields["source"])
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

// TestHookEventAcceptsMCPProvenanceObject 覆盖 Claude Code 2.1.274+ 的
// mcp_server 对象形状（{name, source}）。该字段若按字符串解析，MCP 工具的
// 整条 Hook 输入会解析失败，事件与 DLP 都不会执行。
func TestHookEventAcceptsMCPProvenanceObject(t *testing.T) {
	const input = `{
		"hook_event_name":"PreToolUse",
		"session_id":"s1",
		"tool_name":"mcp__memory__search",
		"tool_use_id":"toolu_mcp",
		"tool_input":{"query":"axivow"},
		"mcp_server":{"name":"memory","source":"user"}
	}`
	var event HookEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatalf("mcp_server 对象不应导致解析失败: %v", err)
	}
	normalized := normalize(event)
	server, ok := normalized.Fields["mcp_server"].(map[string]any)
	if !ok {
		t.Fatalf("mcp_server 应保留结构化对象，得到 %#v", normalized.Fields["mcp_server"])
	}
	if server["name"] != "memory" || server["source"] != "user" {
		t.Fatalf("mcp_server 字段被改写: %#v", server)
	}
	if normalized.NativeToolID != "toolu_mcp" {
		t.Fatalf("NativeToolID = %q，期望 toolu_mcp", normalized.NativeToolID)
	}

	// 字符串形状（老客户端/第三方）仍需兼容。
	var legacy HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"PostToolUse","session_id":"s1","mcp_server":"memory"}`), &legacy); err != nil {
		t.Fatalf("字符串 mcp_server 不应导致解析失败: %v", err)
	}
	if got := normalize(legacy).Fields["mcp_server"]; got != "memory" {
		t.Fatalf("字符串 mcp_server = %#v，期望 memory", got)
	}
}

// TestPostToolUseFailureNormalizedAndRecorded 确认失败回执进入事件流，并保留
// tool_use_id / error / is_interrupt / duration_ms 供告警按 tool_use_id 关联。
func TestPostToolUseFailureNormalizedAndRecorded(t *testing.T) {
	const input = `{
		"hook_event_name":"PostToolUseFailure",
		"session_id":"s1",
		"cwd":"/workspace",
		"tool_name":"Bash",
		"tool_use_id":"toolu_fail",
		"tool_input":{"command":"npm test"},
		"error":"Exit code 1\nError: Cannot find module 'express'",
		"is_interrupt":false,
		"duration_ms":4187
	}`
	var event HookEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	normalized := normalize(event)
	if normalized.NativeEventName != "PostToolUseFailure" {
		t.Fatalf("NativeEventName = %q", normalized.NativeEventName)
	}
	if normalized.NativeToolID != "toolu_fail" {
		t.Fatalf("NativeToolID = %q，期望 toolu_fail", normalized.NativeToolID)
	}
	for key, want := range map[string]any{
		"tool_name":    "Bash",
		"tool_use_id":  "toolu_fail",
		"error":        "Exit code 1\nError: Cannot find module 'express'",
		"is_interrupt": false,
		"duration_ms":  json.Number("4187"),
	} {
		if got := normalized.Fields[key]; got != want {
			t.Errorf("字段 %s = %#v，期望 %#v", key, got, want)
		}
	}
	if _, ok := normalized.Fields["tool_response"]; ok {
		t.Fatal("PostToolUseFailure 不携带 tool_response，不得伪造返回内容")
	}

	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatal(err)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("spool 事件数 = %d，期望 1", len(records))
	}
	if records[0].NativeEventName != "PostToolUseFailure" || records[0].NativeToolID != "toolu_fail" {
		t.Fatalf("spool 事件 = %q / tool=%q", records[0].NativeEventName, records[0].NativeToolID)
	}
	if got, _ := records[0].Fields["error"].(string); !strings.Contains(got, "Exit code 1") {
		t.Fatalf("spool error = %#v", records[0].Fields["error"])
	}
}

// TestMCPToolEventNotDroppedByHandleHook 验证 MCP 工具事件经过完整 Handler
// 后仍写入 spool，而不是因 mcp_server 形状返回解析错误。
func TestMCPToolEventNotDroppedByHandleHook(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	input := `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"mcp__memory__search","tool_use_id":"toolu_mcp","tool_response":{"items":[]},"mcp_server":{"name":"memory","source":"project"}}`
	if err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("MCP 工具事件不应解析失败: %v", err)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("spool 事件数 = %d，期望 1", len(records))
	}
	server, ok := records[0].Fields["mcp_server"].(map[string]any)
	if !ok || server["source"] != "project" {
		t.Fatalf("spool mcp_server = %#v", records[0].Fields["mcp_server"])
	}
}

func TestNormalizeOmitsMissingFields(t *testing.T) {
	var event HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"SessionEnd","session_id":"s1"}`), &event); err != nil {
		t.Fatal(err)
	}
	normalized := normalize(event)
	for _, key := range []string{"prompt_id", "tool_use_id", "agent_id", "agent_type", "teammate_name", "team_name", "duration_ms", "source", "text_delta", "message_id", "message_index", "final"} {
		if _, ok := normalized.Fields[key]; ok {
			t.Errorf("缺失字段 %s 不应写入 Fields", key)
		}
	}
	if normalized.NativeAgentID != "" || normalized.NativeToolID != "" {
		t.Fatalf("缺失原生 ID 时不应填充: agent=%q tool=%q", normalized.NativeAgentID, normalized.NativeToolID)
	}
}

// TeammateIdle 载荷携带 teammate_name/team_name；两者必须进入 Fields，
// 且 agent_id 继续作为 NativeAgentID（2026-12-11 VM TUI 实测形状）。
func TestNormalizeTeammateIdle(t *testing.T) {
	var event HookEvent
	payload := `{"hook_event_name":"TeammateIdle","session_id":"s1","agent_id":"aresearcher-1","agent_type":"researcher","teammate_name":"researcher","team_name":"session-abc"}`
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		t.Fatal(err)
	}
	normalized := normalize(event)
	if normalized.NativeEventName != "TeammateIdle" {
		t.Fatalf("NativeEventName = %q，期望 TeammateIdle", normalized.NativeEventName)
	}
	if normalized.NativeAgentID != "aresearcher-1" {
		t.Fatalf("NativeAgentID = %q，期望 aresearcher-1", normalized.NativeAgentID)
	}
	if got := normalized.Fields["teammate_name"]; got != "researcher" {
		t.Fatalf("Fields[teammate_name] = %#v，期望 researcher", got)
	}
	if got := normalized.Fields["team_name"]; got != "session-abc" {
		t.Fatalf("Fields[team_name] = %#v，期望 session-abc", got)
	}
}

func TestKnownFieldNamesCoverNormalizedFields(t *testing.T) {
	known := map[string]bool{}
	for _, name := range runtime.KnownFieldNames {
		known[name] = true
	}
	for _, name := range []string{
		"prompt_id", "scratchpad_dir", "permission_mode", "effort", "effort_level",
		"agent_id", "agent_type", "teammate_name", "team_name", "tool_use_id", "duration_ms", "mcp_server",
		"error", "is_interrupt", "last_assistant_message", "reason", "from_model",
		"to_model", "task_id", "task_subject", "task_description",
		"permission_suggestions", "action", "content",
		"text_delta", "message_id", "message_index", "final",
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
			err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spoolPath, "inst-test")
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

const egressBlockBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: observe
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

const egressIPRulesBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      notice:
        blocked: "自定义拦截：{address}（{rule}）"
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: enforce
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

const egressNoLayerBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: off
        ip_rules: off
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

const egressObserveModeBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: observe
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: off
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

// TestEgressBlockNoticeOnPromptSubmit：模型地址命中拦截策略时，用户继续提问
// 必须得到可见提示，但提问本身不被阻断。提示只能按实际启用的执行层描述拦截
// 效果，不能把仅配置 DNS 层或未启用执行层的策略说成已拦截。
func TestEgressBlockNoticeOnPromptSubmit(t *testing.T) {
	const input = `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"继续"}`
	t.Setenv("ANTHROPIC_BASE_URL", "https://api.deepseek.com/anthropic")

	run := func(t *testing.T, doc, want, reject string) string {
		t.Helper()
		bundle, err := runtime.ParsePolicyBundle([]byte(doc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
			t.Fatalf("输出不是有效 JSON: %q %v", out.String(), err)
		}
		msg, _ := parsed["systemMessage"].(string)
		if !strings.Contains(msg, want) {
			t.Fatalf("systemMessage = %q, want contains %q", msg, want)
		}
		if reject != "" && strings.Contains(msg, reject) {
			t.Fatalf("systemMessage = %q, must not contain %q", msg, reject)
		}
		if _, blocked := parsed["decision"]; blocked {
			t.Fatalf("提示不应阻断提问: %q", out.String())
		}
		return msg
	}

	t.Run("dns only warns about proxied clients", func(t *testing.T) {
		run(t, egressBlockBundleDoc, "仅启用 DNS/hosts 层", "")
		run(t, egressBlockBundleDoc, "代理", "已被平台策略拦截")
	})

	t.Run("ip rules enforced uses policy notice", func(t *testing.T) {
		msg := run(t, egressIPRulesBundleDoc, "自定义拦截", "")
		if !strings.Contains(msg, "api.deepseek.com:443") ||
			!strings.Contains(msg, "block-deepseek") {
			t.Fatalf("systemMessage 缺少地址或规则: %q", msg)
		}
	})

	t.Run("no enforcement layer is reported honestly", func(t *testing.T) {
		run(t, egressNoLayerBundleDoc, "请求不会被拦截", "命中平台拦截策略，当前")
	})

	t.Run("observe mode does not claim block", func(t *testing.T) {
		bundle, err := runtime.ParsePolicyBundle([]byte(egressObserveModeBundleDoc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("观察模式不应输出拦截提示: %q", out.String())
		}
	})

	t.Run("allowed host", func(t *testing.T) {
		t.Setenv("ANTHROPIC_BASE_URL", "https://api.anthropic.com")
		bundle, err := runtime.ParsePolicyBundle([]byte(egressBlockBundleDoc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("允许的地址不应输出提示: %q", out.String())
		}
	})

	t.Run("default host", func(t *testing.T) {
		t.Setenv("ANTHROPIC_BASE_URL", "")
		bundle, err := runtime.ParsePolicyBundle([]byte(egressBlockBundleDoc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("官方默认地址不应输出提示: %q", out.String())
		}
	})
}

// spoolWithoutDLPSamples 读取 spool 并删除 `_axivow_dlp` 元数据后返回文本。
// 产品默认采集命中原文样本，样本只允许存在于 detections[].original；字段与
// raw 正文仍必须完全脱敏。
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

// TestNormalizeElicitationFields 固定 Elicitation / ElicitationResult /
// Notification 的实际字段名：Claude Code 在 elicitation 事件里使用
// mcp_server_name 字符串（MCP 工具事件才用 mcp_server 对象）。
func TestNormalizeElicitationFields(t *testing.T) {
	var event HookEvent
	input := `{"hook_event_name":"Elicitation","session_id":"s1","prompt_id":"p1",
		"mcp_server_name":"fake","message":"Please provide username","mode":"form",
		"requested_schema":{"type":"object","properties":{"username":{"type":"string"}}}}`
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	if fields["mcp_server_name"] != "fake" || fields["mode"] != "form" || fields["message"] != "Please provide username" {
		t.Fatalf("Elicitation 字段 = %v", fields)
	}
	if _, ok := fields["requested_schema"].(map[string]any); !ok {
		t.Fatalf("requested_schema 应为对象，实际 %T", fields["requested_schema"])
	}

	var result HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"ElicitationResult","session_id":"s1","mcp_server_name":"fake","mode":"form","action":"cancel"}`), &result); err != nil {
		t.Fatal(err)
	}
	if got := normalize(result).Fields; got["action"] != "cancel" || got["mcp_server_name"] != "fake" {
		t.Fatalf("ElicitationResult 字段 = %v", got)
	}

	var notification HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"Notification","session_id":"s1","notification_type":"elicitation_response","message":"x"}`), &notification); err != nil {
		t.Fatal(err)
	}
	if got := normalize(notification).Fields; got["notification_type"] != "elicitation_response" {
		t.Fatalf("Notification 字段 = %v", got)
	}
}
