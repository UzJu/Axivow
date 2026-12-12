package claudecode

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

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
