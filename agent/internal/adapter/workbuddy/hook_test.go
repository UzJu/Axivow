package workbuddy

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// readFixture 读取 testdata/hooks 下的夹具，name 需包含 .json 扩展名。
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hooks", name))
	if err != nil {
		t.Fatalf("读取夹具 %s 失败: %v", name, err)
	}
	return data
}

func TestNormalizePreToolUse(t *testing.T) {
	data := readFixture(t, "pre_tool_use.json")
	e, err := ParseHookEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	got := Normalize(e)
	if got.Product != ProductID {
		t.Fatalf("product = %q", got.Product)
	}
	if got.NativeEventName != "PreToolUse" || got.NativeSessionID != "fixture-session-0001" {
		t.Fatalf("native identity mismatch: %+v", got)
	}
	if got.NativeToolID != "toolu_fixture_0001" {
		t.Fatalf("native tool id = %q", got.NativeToolID)
	}
	if _, ok := got.Fields["tool_input"]; !ok {
		t.Fatal("tool_input missing")
	}
}

func TestNormalizeToleratesMissingToolResponse(t *testing.T) {
	data := []byte(`{"hook_event_name":"PostToolUse","session_id":"s","tool_name":"Read"}`)
	e, err := ParseHookEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	got := Normalize(e)
	if _, ok := got.Fields["tool_response"]; ok {
		t.Fatal("missing tool_response must not appear as a field")
	}
}

func TestKnownFieldNamesMatchNormalize(t *testing.T) {
	// 用全字段夹具断言 Normalize 产出的键集合 == KnownFieldNames 的子集，
	// 且差异只能是“该事件不提供的字段”。
	e, err := ParseHookEvent(readFixture(t, "all_fields.json"))
	if err != nil {
		t.Fatal(err)
	}
	fields := Normalize(e).Fields
	for name := range fields {
		if !slices.Contains(KnownFieldNames, name) {
			t.Fatalf("normalize produced undeclared field %q", name)
		}
	}
}

// TestKnownFieldNamesMatchesContractTable 冻结契约字段表的 23 项与顺序。
func TestKnownFieldNamesMatchesContractTable(t *testing.T) {
	want := []string{
		"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
		"cwd", "permission_mode", "generation_id", "model", "client", "version",
		"source", "reason", "trigger", "custom_instructions", "compact_summary",
		"notification_type", "message", "agent_id", "agent_type",
		"stop_hook_active", "last_assistant_message",
	}
	if !slices.Equal(KnownFieldNames, want) {
		t.Fatalf("KnownFieldNames = %v, want %v", KnownFieldNames, want)
	}
}

// TestNormalizeAllFieldsCoversKnownFieldNames 断言全字段夹具经 Normalize 后
// 产出 KnownFieldNames 的每一项，避免字段表里出现无法产出的死字段。
func TestNormalizeAllFieldsCoversKnownFieldNames(t *testing.T) {
	e, err := ParseHookEvent(readFixture(t, "all_fields.json"))
	if err != nil {
		t.Fatal(err)
	}
	fields := Normalize(e).Fields
	for _, name := range KnownFieldNames {
		if _, ok := fields[name]; !ok {
			t.Fatalf("all_fields.json 未覆盖字段 %q", name)
		}
	}
}

func TestParseHookEventPreservesUnknownFields(t *testing.T) {
	e, err := ParseHookEvent([]byte(`{"hook_event_name":"PreToolUse","session_id":"s","future_field":{"nested":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Extra["future_field"]; !ok {
		t.Fatal("unknown field must be preserved in Extra")
	}
	if _, ok := e.Extra["hook_event_name"]; ok {
		t.Fatal("declared field must not appear in Extra")
	}
}

func TestParseHookEventRejectsInvalidJSON(t *testing.T) {
	if _, err := ParseHookEvent([]byte(`{"hook_event_name":`)); err == nil {
		t.Fatal("期望解析失败，实际通过")
	}
}

func TestNormalizePrefersToolUseIDOverCallID(t *testing.T) {
	e, err := ParseHookEvent([]byte(`{"hook_event_name":"PostToolUse","tool_use_id":"toolu_1","call_id":"call_1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := Normalize(e).NativeToolID; got != "toolu_1" {
		t.Fatalf("NativeToolID = %q, want toolu_1", got)
	}
}

func TestNormalizeFallsBackToCallID(t *testing.T) {
	e, err := ParseHookEvent([]byte(`{"hook_event_name":"PostToolUse","call_id":"call_1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := Normalize(e).NativeToolID; got != "call_1" {
		t.Fatalf("NativeToolID = %q, want call_1", got)
	}
}

// TestNormalizeAllFixtures 覆盖 Task 1 提供的 12 个事件夹具，确认解析与原生
// 事件名映射一致。
func TestNormalizeAllFixtures(t *testing.T) {
	fixtures := map[string]string{
		"session_start.json":      "SessionStart",
		"session_end.json":        "SessionEnd",
		"subagent_start.json":     "SubagentStart",
		"subagent_stop.json":      "SubagentStop",
		"user_prompt_submit.json": "UserPromptSubmit",
		"pre_tool_use.json":       "PreToolUse",
		"post_tool_use.json":      "PostToolUse",
		"permission_request.json": "PermissionRequest",
		"notification.json":       "Notification",
		"stop.json":               "Stop",
		"pre_compact.json":        "PreCompact",
		"post_compact.json":       "PostCompact",
	}
	for file, wantEvent := range fixtures {
		e, err := ParseHookEvent(readFixture(t, file))
		if err != nil {
			t.Fatalf("%s 解析失败: %v", file, err)
		}
		got := Normalize(e)
		if got.NativeEventName != wantEvent {
			t.Fatalf("%s NativeEventName = %q, want %q", file, got.NativeEventName, wantEvent)
		}
		if got.Product != ProductID {
			t.Fatalf("%s product = %q", file, got.Product)
		}
		if got.NativeSessionID != "fixture-session-0001" {
			t.Fatalf("%s session = %q", file, got.NativeSessionID)
		}
	}
}
