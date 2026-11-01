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
	if string(out[0].Normalized) != raw {
		t.Fatalf("unparseable normalized fields must be kept as-is, got %q", string(out[0].Normalized))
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
