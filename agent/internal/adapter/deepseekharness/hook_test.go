package deepseekharness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const testSecret = "sk-abcdefghijklmnopqrstuvwxyz123456"

func bridgePayload(t *testing.T, eventName string, event, ctx map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"schema":          bridgeSchemaV1,
		"event_name":      eventName,
		"harness_version": MinSupportedVersion,
		"plugin_version":  "0.1.0",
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

func baseCtx() map[string]any {
	return map[string]any{
		"session_id":   "session-1",
		"agent_id":     "agent-1",
		"cwd":          "/workspace",
		"profile":      "web",
		"harness_home": "/home/user/.dsh",
	}
}

func blockPolicy(event string) runtime.Policy {
	return runtime.Policy{
		Version:  "rev-test",
		Mode:     runtime.ModeBlock,
		Products: []string{productID},
		Rules: []runtime.Rule{{
			ID:       "rule-1",
			Priority: 1,
			Event:    event,
			Field:    "tool_input",
			Action:   runtime.ActionDeny,
		}},
	}
}

// runHookNoSpool evaluates one payload without touching the event spool. On
// some Windows hosts the runtime file lock is unavailable ("Access is
// denied"), which makes AppendEventRecord fail for every product; decision
// behavior must still be testable there.
func runHookNoSpool(t *testing.T, payload []byte, policy runtime.Policy) string {
	t.Helper()
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(payload), &out, policy, "", "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String()
}

// recordingSpool probes the runtime event spool and skips the test when the
// host cannot create and lock it. The gap is reported rather than hidden: the
// adapter itself has no say in the runtime's file locking.
func recordingSpool(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	probe := filepath.Join(dir, "probe.jsonl")
	err := runtime.AppendEventRecord(probe, runtime.EventRecord{
		EventID: "probe", NativeEventName: "probe", AgentProduct: productID,
		Surface: "unknown", ObservedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Skipf("本机 runtime 事件 spool 不可写（%v）；跳过记录断言", err)
	}
	return filepath.Join(dir, "events.jsonl")
}

func runHookRecording(t *testing.T, payload []byte, policy runtime.Policy) (string, string) {
	t.Helper()
	spool := recordingSpool(t)
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(payload), &out, policy, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String(), spool
}

func readEvents(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 spool: %v", err)
	}
	var records []runtime.EventRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec runtime.EventRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("解析 spool 行: %v", err)
		}
		records = append(records, rec)
	}
	return records
}

// 两个同步控制点尚未在真实 Harness 运行时验证：策略命中只能记录
// would_block，不能声称已阻断（契约 §8 / S01.6）。
func TestHandleHookToolGateRecordsWouldBlockUntilVerified(t *testing.T) {
	payload := bridgePayload(t, "tools/pre-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "curl -H 'Authorization: Bearer " + testSecret + "'"},
	}, baseCtx())
	out := runHookNoSpool(t, payload, blockPolicy("tools/pre-execute"))

	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策不是 JSON: %q (%v)", out, err)
	}
	if decision["action"] != "allow" || decision["would_action"] != "deny" || decision["rule_id"] != "rule-1" {
		t.Fatalf("decision = %v", decision)
	}
}

func TestHandleHookObserveModeReturnsWouldAction(t *testing.T) {
	policy := blockPolicy("tools/pre-execute")
	policy.Mode = runtime.ModeObserve
	payload := bridgePayload(t, "tools/pre-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "echo " + testSecret},
	}, baseCtx())
	out := runHookNoSpool(t, payload, policy)
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策不是 JSON: %q", out)
	}
	if decision["action"] != "allow" || decision["would_action"] != "deny" {
		t.Fatalf("decision = %v", decision)
	}
}

func TestHandleHookAllowsCleanToolGate(t *testing.T) {
	payload := bridgePayload(t, "tools/pre-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "ls"},
	}, baseCtx())
	out := runHookNoSpool(t, payload, blockPolicy("tools/pre-execute"))
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策不是 JSON: %q", out)
	}
	if decision["action"] != "allow" {
		t.Fatalf("decision = %v", decision)
	}
}

// tools/post-execute is not a registered event: the durable tool/result
// session event already records the outcome once. A payload naming it is
// rejected as unknown and must never produce a denial.
func TestHandleHookUnknownPostExecuteEmitsNoDecision(t *testing.T) {
	payload := bridgePayload(t, "tools/post-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "echo " + testSecret},
		"result":    map[string]any{"is_error": false, "content": []any{map[string]any{"type": "text", "text": "ok"}}},
	}, baseCtx())
	out := runHookNoSpool(t, payload, blockPolicy("tools/post-execute"))
	if strings.TrimSpace(out) != "" {
		t.Fatalf("post-execute must not emit a decision, got %q", out)
	}
}

func TestHandleHookRejectsOversizePayload(t *testing.T) {
	big := strings.Repeat("a", maxHookBytes+16)
	payload := []byte(`{"schema":"` + bridgeSchemaV1 + `","event_name":"tools/pre-execute","event":{"id":"` + big + `"},"ctx":{}}`)
	spool := recordingSpool(t)
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(payload), &out, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readEvents(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("records = %+v", records)
	}
}

func TestHandleHookDisabledReturnsExplicitAllow(t *testing.T) {
	a := New()
	a.Configure(Configuration{Enabled: false})
	payload := bridgePayload(t, "tools/pre-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "echo " + testSecret},
	}, baseCtx())
	var out bytes.Buffer
	if err := a.HandleHook(bytes.NewReader(payload), &out, blockPolicy("tools/pre-execute"), "", "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	var decision map[string]any
	if err := json.Unmarshal(out.Bytes(), &decision); err != nil {
		t.Fatalf("decision = %q", out.String())
	}
	if decision["action"] != "allow" {
		t.Fatalf("decision = %v", decision)
	}
}

func TestHandleHookEnabledMethodStillAnswersWouldBlock(t *testing.T) {
	a := New()
	a.Configure(Configuration{Enabled: true})
	payload := bridgePayload(t, "tools/pre-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "echo " + testSecret},
	}, baseCtx())
	var out bytes.Buffer
	if err := a.HandleHook(bytes.NewReader(payload), &out, blockPolicy("tools/pre-execute"), "", "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	var decision map[string]any
	if err := json.Unmarshal(out.Bytes(), &decision); err != nil {
		t.Fatalf("decision = %q", out.String())
	}
	if decision["action"] != "allow" || decision["would_action"] != "deny" {
		t.Fatalf("decision = %v", decision)
	}
}

func TestHandleHookRecordsObservationAndDecision(t *testing.T) {
	payload := bridgePayload(t, "tools/pre-execute", map[string]any{
		"call_id":   "call-1",
		"name":      "bash",
		"arguments": map[string]any{"command": "curl -H 'Authorization: Bearer " + testSecret + "'"},
	}, baseCtx())
	_, spool := runHookRecording(t, payload, blockPolicy("tools/pre-execute"))
	records := readEvents(t, spool)
	if len(records) != 2 {
		t.Fatalf("records = %d, want observation + decision", len(records))
	}
	obs := records[0]
	if obs.AgentProduct != productID || obs.NativeEventName != "tools/pre-execute" {
		t.Fatalf("observation = %+v", obs)
	}
	if obs.NativeSessionID != "session-1" || obs.NativeToolID != "call-1" {
		t.Fatalf("native ids = %q/%q", obs.NativeSessionID, obs.NativeToolID)
	}
	if obs.Fields["tool_name"] != "bash" {
		t.Fatalf("fields = %v", obs.Fields)
	}
	dec := records[1]
	if dec.NativeEventName != policyDecisionEventName {
		t.Fatalf("decision record = %+v", dec)
	}
	if dec.Fields["execution_status"] != "not_applied" {
		t.Fatalf("execution_status = %v", dec.Fields["execution_status"])
	}
}

func TestHandleHookRecordsPluginCoverageGap(t *testing.T) {
	payload := bridgePayload(t, coverageGapEventName, map[string]any{
		"reason":       "observe_queue_overflow",
		"native_event": "tool/call",
	}, baseCtx())
	spool := recordingSpool(t)
	if err := HandleHook(bytes.NewReader(payload), &bytes.Buffer{}, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readEvents(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != coverageGapEventName {
		t.Fatalf("record = %+v", rec)
	}
	if !strings.Contains(rec.Fields["error"].(string), "observe_queue_overflow") {
		t.Fatalf("fields = %v", rec.Fields)
	}
	if len(rec.Coverage) == 0 {
		t.Fatal("coverage gap must declare a coverage state")
	}
}

func TestHandleHookUnknownEventRecordsGap(t *testing.T) {
	payload := bridgePayload(t, "tools/unknown", map[string]any{}, baseCtx())
	spool := recordingSpool(t)
	if err := HandleHook(bytes.NewReader(payload), &bytes.Buffer{}, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readEvents(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("records = %+v", records)
	}
}

func normalizeEvent(t *testing.T, eventName string, event map[string]any) adapter.RuntimeEvent {
	t.Helper()
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	ctxRaw, err := json.Marshal(baseCtx())
	if err != nil {
		t.Fatal(err)
	}
	return normalize(BridgeEvent{
		Schema:         bridgeSchemaV1,
		EventName:      eventName,
		HarnessVersion: MinSupportedVersion,
		Event:          raw,
		Ctx:            ctxRaw,
		Profile:        "web",
	})
}

func TestNormalizeUserMessage(t *testing.T) {
	ev := normalizeEvent(t, "user/message", map[string]any{
		"id": "message-1",
		"content": []any{
			map[string]any{"type": "text", "text": "hello"},
			map[string]any{"type": "image"},
		},
		"source": map[string]any{"kind": "user"},
	})
	if ev.NativeSessionID != "session-1" || ev.SessionSource != "native" {
		t.Fatalf("session = %q/%q", ev.NativeSessionID, ev.SessionSource)
	}
	if ev.Fields["prompt"] != "hello" || ev.Fields["message_id"] != "message-1" {
		t.Fatalf("fields = %v", ev.Fields)
	}
	types, _ := ev.Fields["content_types"].([]string)
	if len(types) != 2 {
		t.Fatalf("content_types = %v", ev.Fields["content_types"])
	}
}

func TestNormalizeToolCallParsesArguments(t *testing.T) {
	ev := normalizeEvent(t, "tool/call", map[string]any{
		"turn": 1, "step": 2, "callId": "call-9", "name": "bash",
		"arguments": `{"command":"ls -la"}`,
	})
	input, ok := ev.Fields["tool_input"].(map[string]any)
	if !ok || input["command"] != "ls -la" {
		t.Fatalf("tool_input = %v", ev.Fields["tool_input"])
	}
	if ev.NativeToolID != "call-9" || ev.Fields["tool_name"] != "bash" {
		t.Fatalf("ids = %q fields = %v", ev.NativeToolID, ev.Fields)
	}
}

func TestNormalizeToolResultStatus(t *testing.T) {
	ev := normalizeEvent(t, "tool/result", map[string]any{
		"turn": 1, "step": 2,
		"message": map[string]any{
			"id": "result-1", "toolCallId": "call-9", "isError": true,
			"content": []any{map[string]any{"type": "text", "text": "boom"}},
		},
		"error": map[string]any{"name": "ToolError", "code": "E_FAIL"},
	})
	if ev.Fields["tool_status"] != "error" || ev.Fields["tool_result"] != "boom" {
		t.Fatalf("fields = %v", ev.Fields)
	}
	if ev.Fields["error"] != "ToolError: E_FAIL" {
		t.Fatalf("error = %v", ev.Fields["error"])
	}
}

func TestNormalizeToolOutcome(t *testing.T) {
	ev := normalizeEvent(t, "AxivowToolOutcome", map[string]any{
		"call_id": "call-9", "name": "bash", "tool_status": "ok",
		"action": "allow", "would_action": "deny", "rule_id": "rule-1",
	})
	if ev.Fields["rule_id"] != "rule-1" || ev.Fields["would_action"] != "deny" {
		t.Fatalf("fields = %v", ev.Fields)
	}
}

func TestEventInstanceIDPrefersEnvelopeProfile(t *testing.T) {
	rawCtx, err := json.Marshal(map[string]any{"harness_home": "/harness"})
	if err != nil {
		t.Fatal(err)
	}
	got := eventInstanceID(BridgeEvent{Profile: "headless", Ctx: rawCtx}, "fallback")
	if want := instanceID("/harness", "headless"); got != want {
		t.Fatalf("instance = %q, want %q", got, want)
	}
	if got := eventInstanceID(BridgeEvent{Ctx: rawCtx}, "fallback"); got != "fallback" {
		t.Fatalf("missing profile must use the fallback, got %q", got)
	}
}

func TestNormalizeTruncationFlag(t *testing.T) {
	ev := normalizeEvent(t, "tool/call", map[string]any{"callId": "c1", "payload_truncated": true})
	if ev.Fields["payload_truncated"] != true {
		t.Fatalf("fields = %v", ev.Fields)
	}
}
