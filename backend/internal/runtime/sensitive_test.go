package runtime

import (
	"encoding/json"
	"testing"
)

func sensitiveTestEvent(normalized string) StoredEvent {
	return StoredEvent{
		EventID:       "e1",
		Normalized:    json.RawMessage(normalized),
		NativePayload: json.RawMessage(`{"raw":"payload"}`),
	}
}

func sensitiveTestFields(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal normalized fields %q: %v", string(raw), err)
	}
	return fields
}

func TestProjectEventsSensitiveKeepsOriginal(t *testing.T) {
	in := []StoredEvent{sensitiveTestEvent(`{"prompt":"secret","tool_input":{"command":"ls"},"tool_response":"ok","tool_name":"Bash"}`)}

	out := ProjectEvents(in, true)
	if len(out) != 1 {
		t.Fatalf("want 1 event, got %d", len(out))
	}
	fields := sensitiveTestFields(t, out[0].Normalized)
	if fields["prompt"] != "secret" {
		t.Fatalf("sensitive=true must keep prompt: %+v", fields)
	}
	if _, ok := fields["tool_input"]; !ok {
		t.Fatalf("sensitive=true must keep tool_input: %+v", fields)
	}
	if _, ok := fields["tool_response"]; !ok {
		t.Fatalf("sensitive=true must keep tool_response: %+v", fields)
	}
	if out[0].NativePayload == nil {
		t.Fatal("sensitive=true must keep native_payload")
	}
}

func TestProjectEventsNonSensitiveStripsSensitiveFields(t *testing.T) {
	in := []StoredEvent{sensitiveTestEvent(`{"prompt":"secret","tool_input":{"command":"ls"},"tool_response":"ok","tool_name":"Bash","cwd":"/tmp"}`)}

	out := ProjectEvents(in, false)
	if len(out) != 1 {
		t.Fatalf("want 1 event, got %d", len(out))
	}
	fields := sensitiveTestFields(t, out[0].Normalized)
	for _, key := range []string{"prompt", "tool_input", "tool_response"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("sensitive field %q must be removed: %+v", key, fields)
		}
	}
	if fields["tool_name"] != "Bash" || fields["cwd"] != "/tmp" {
		t.Fatalf("non-sensitive fields must be kept: %+v", fields)
	}
	if out[0].NativePayload != nil {
		t.Fatalf("native_payload must be cleared, got %s", out[0].NativePayload)
	}

	// 入参底层数据不得被修改。
	original := sensitiveTestFields(t, in[0].Normalized)
	if original["prompt"] != "secret" {
		t.Fatalf("input event must not be mutated: %+v", original)
	}
	if in[0].NativePayload == nil {
		t.Fatal("input event native_payload must not be mutated")
	}
}

func TestProjectEventsNonSensitiveUnparseableNormalized(t *testing.T) {
	const raw = "not-json"
	in := []StoredEvent{sensitiveTestEvent(raw)}

	out := ProjectEvents(in, false)
	// 无法解析时不能把原文透传给无权限用户：保守返回空投影。
	if string(out[0].Normalized) != "{}" {
		t.Fatalf("unparseable normalized fields must project to {}, got %q", string(out[0].Normalized))
	}
	if out[0].NativePayload != nil {
		t.Fatalf("native_payload must still be cleared, got %s", out[0].NativePayload)
	}
}

func TestProjectEventsEmptyInput(t *testing.T) {
	if out := ProjectEvents(nil, false); out == nil {
		t.Fatal("ProjectEvents must return an empty slice, not nil")
	}
	if out := ProjectEvents(nil, true); out == nil {
		t.Fatal("ProjectEvents must return an empty slice, not nil")
	}
}

// TestProjectEventsDSHContentAliases：DSH 的 output/tool_result 与 Claude 的
// prompt/tool_input/tool_response 受同一条正文权限控制，不能因字段名不同绕过。
func TestProjectEventsDSHContentAliases(t *testing.T) {
	normalized := `{"output":"assistant secret","tool_result":"tool secret","prompt":"user secret","tool_name":"bash","tool_status":"ok","tool_call_id":"call-1"}`
	in := []StoredEvent{sensitiveTestEvent(normalized)}

	out := ProjectEvents(in, false)
	fields := sensitiveTestFields(t, out[0].Normalized)
	for _, key := range []string{"output", "tool_result", "prompt"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("content field %q must be removed without permission: %+v", key, fields)
		}
	}
	for _, key := range []string{"tool_name", "tool_status", "tool_call_id"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("non-content evidence %q must remain: %+v", key, fields)
		}
	}

	withPermission := ProjectEvents([]StoredEvent{sensitiveTestEvent(normalized)}, true)
	kept := sensitiveTestFields(t, withPermission[0].Normalized)
	for _, key := range []string{"output", "tool_result", "prompt"} {
		if _, ok := kept[key]; !ok {
			t.Fatalf("content field %q must be kept with permission: %+v", key, kept)
		}
	}
}
