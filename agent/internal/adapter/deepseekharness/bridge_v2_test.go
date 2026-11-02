package deepseekharness

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func v2Payload(t *testing.T, eventID, eventName string, event, ctx map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"schema":          bridgeSchemaV2,
		"event_id":        eventID,
		"event_name":      eventName,
		"harness_version": MinSupportedVersion,
		"plugin_version":  "0.2.0",
		"profile":         "web",
		"received_at_ms":  1761912345000,
		"event":           event,
		"ctx":             ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func v2Ctx() map[string]any {
	return map[string]any{
		"session_id":   "session-1",
		"agent_id":     "agent-1",
		"cwd":          "/workspace",
		"profile":      "web",
		"harness_home": "/home/user/.dsh",
		"runtime_id":   "runtime-1",
		"run_id":       "run-1",
		"source_seq":   7,
		"native_seq":   42,
		"native_time":  1761912345000,
	}
}

func TestV2EventIDStableAcrossDeliveries(t *testing.T) {
	payload := v2Payload(t, "evt-stable", "tool/call", map[string]any{
		"callId": "call-1", "name": "bash", "arguments": `{"command":"ls"}`,
	}, v2Ctx())
	spool := recordingSpool(t)
	for i := 0; i < 2; i++ {
		if err := HandleHook(bytes.NewReader(payload), &bytes.Buffer{}, runtime.Policy{}, spool, "instance-1"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
	}
	records := readEvents(t, spool)
	if len(records) != 2 {
		t.Fatalf("records = %d", len(records))
	}
	if records[0].EventID != "evt-stable" || records[1].EventID != "evt-stable" {
		t.Fatalf("helper and CLI retry must reuse the envelope id: %q / %q", records[0].EventID, records[1].EventID)
	}
	if !records[0].ObservedAt.Equal(records[1].ObservedAt) {
		t.Fatalf("retries must not change the source observation time: %v / %v", records[0].ObservedAt, records[1].ObservedAt)
	}
	if !records[0].ObservedAt.Equal(time.UnixMilli(1761912345000).UTC()) {
		t.Fatalf("source native_time must win, got %v", records[0].ObservedAt)
	}
}

func TestNormalizeToolResultNativeID(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"message": map[string]any{
			"id": "result-1", "toolCallId": "call-9", "isError": true,
			"content": []any{map[string]any{"type": "text", "text": "boom"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctxRaw, err := json.Marshal(v2Ctx())
	if err != nil {
		t.Fatal(err)
	}
	ev := normalize(BridgeEvent{Schema: bridgeSchemaV2, EventID: "evt-1", EventName: "tool/result", Event: raw, Ctx: ctxRaw})
	if ev.NativeToolID != "call-9" {
		t.Fatalf("tool result must carry message.toolCallId as native id, got %q", ev.NativeToolID)
	}
	if ev.Fields["tool_call_id"] != "call-9" || ev.Fields["tool_status"] != "error" {
		t.Fatalf("fields = %v", ev.Fields)
	}
}

func TestV2RunIDPreserved(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"callId": "call-1", "name": "bash"})
	ctxRaw, _ := json.Marshal(v2Ctx())
	ev := normalize(BridgeEvent{Schema: bridgeSchemaV2, EventID: "evt-1", EventName: "tool/call", Event: raw, Ctx: ctxRaw})
	if ev.SessionRunID != "run-1" {
		t.Fatalf("run id = %q", ev.SessionRunID)
	}
	if ev.NativeSchemaVersion != "v2" {
		t.Fatalf("native schema version = %q", ev.NativeSchemaVersion)
	}
	if ev.ID != "evt-1" {
		t.Fatalf("event id = %q", ev.ID)
	}
}

func TestLifecycleMetadataScrubbedAndRecorded(t *testing.T) {
	ctx := v2Ctx()
	ctx["lifecycle_incomplete"] = true
	ctx["start_observed"] = false
	ctx["unknown_secret"] = "sk-should-not-be-copied"
	payload := v2Payload(t, "evt-life", "agent/status", map[string]any{"status": "idle"}, ctx)
	spool := recordingSpool(t)
	if err := HandleHook(bytes.NewReader(payload), &bytes.Buffer{}, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readEvents(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	fields := records[0].Fields
	if fields["runtime_id"] != "runtime-1" || fields["status"] != "idle" {
		t.Fatalf("fields = %v", fields)
	}
	if fields["lifecycle_incomplete"] != true || fields["start_observed"] != false {
		t.Fatalf("lifecycle evidence must be preserved: %v", fields)
	}
	for _, value := range fields {
		if text, ok := value.(string); ok && text == "sk-should-not-be-copied" {
			t.Fatal("unknown ctx fields must not be copied into normalized fields")
		}
	}
	if records[0].SessionRunID != "run-1" || records[0].NativeSchemaVersion != "v2" {
		t.Fatalf("lifecycle record = %+v", records[0])
	}
}

func TestV1LegacyRemainsReadable(t *testing.T) {
	payload := bridgePayload(t, "turn/start", map[string]any{"turn": 1}, baseCtx())
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(payload), &out, runtime.Policy{}, "", "instance-1"); err != nil {
		t.Fatalf("v1 payload must stay readable: %v", err)
	}
	ev, err := parseBridgeEvent(payload)
	if err != nil {
		t.Fatalf("parse v1: %v", err)
	}
	normalized := normalize(ev)
	if normalized.NativeSchemaVersion != "v1" || normalized.ID == "" {
		t.Fatalf("v1 must be marked legacy, got %+v", normalized)
	}
	if normalized.SessionRunID != "" {
		t.Fatalf("v1 must not invent a run id, got %q", normalized.SessionRunID)
	}
}

func TestMissingSessionNotGuessed(t *testing.T) {
	ctx := v2Ctx()
	delete(ctx, "session_id")
	delete(ctx, "run_id")
	delete(ctx, "source_seq")
	payload := v2Payload(t, "evt-nosession", "AxivowCoverageGap", map[string]any{"reason": "plugin_reported_gap"}, ctx)
	spool := recordingSpool(t)
	if err := HandleHook(bytes.NewReader(payload), &bytes.Buffer{}, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readEvents(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	if records[0].NativeSessionID != "" {
		t.Fatalf("missing session must stay empty, got %q", records[0].NativeSessionID)
	}
	if records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("record = %+v", records[0])
	}
}

func TestV2RequiresEventIdentity(t *testing.T) {
	ctx := v2Ctx()
	ctx["run_id"] = ""
	payload := v2Payload(t, "evt-1", "tool/call", map[string]any{"callId": "call-1"}, ctx)
	spool := recordingSpool(t)
	if err := HandleHook(bytes.NewReader(payload), &bytes.Buffer{}, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readEvents(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("a v2 session event without run context must become a gap, got %+v", records)
	}
}
