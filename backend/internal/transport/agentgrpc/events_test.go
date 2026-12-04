package agentgrpc

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// recordingRuntimeStore captures ingested events so tests can assert the gRPC
// mapping without a database.
type recordingRuntimeStore struct {
	runtime.Store
	orgID  string
	events []runtime.Event
}

func (r *recordingRuntimeStore) IngestEvents(_ context.Context, orgID string, events []runtime.Event) (int, error) {
	r.orgID = orgID
	r.events = append(r.events, events...)
	return len(events), nil
}

func TestHandleEventsMapsFieldCoverage(t *testing.T) {
	store := &recordingRuntimeStore{}
	srv := NewServer(nil, nil, nil, nil, store, nil)
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}
	batch := &agentv1.RuntimeEventBatch{Events: []*agentv1.RuntimeEvent{
		{
			EventId:         "evt-coverage",
			Sequence:        7,
			AgentProduct:    "codex",
			Surface:         "cli",
			NativeEventName: "PreToolUse",
			NativeSessionId: "sess-coverage",
			NativeToolId:    "tool-1",
			FieldCoverage: []*agentv1.FieldCoverage{
				{FieldPath: "tool_input", State: agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_OBSERVED, Reason: "hook 未提供"},
				{FieldPath: "tool_name", State: agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED},
				{FieldPath: "cwd", State: agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED},
				{FieldPath: "permission", State: agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN},
				{FieldPath: "unset", State: agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNSPECIFIED},
			},
		},
		{
			EventId:         "evt-no-coverage",
			Sequence:        8,
			AgentProduct:    "codex",
			Surface:         "cli",
			NativeEventName: "PostToolUse",
			NativeSessionId: "sess-coverage",
		},
	}}
	if err := srv.handleEvents(context.Background(), out, endpointInst(), &agentv1.AgentHello{InstallationId: "inst-1"}, batch); err != nil {
		t.Fatalf("handleEvents: %v", err)
	}
	if store.orgID != "org-1" || len(store.events) != 2 {
		t.Fatalf("orgID=%q events=%d", store.orgID, len(store.events))
	}
	if len(stream.sentFrames()) != 1 {
		t.Fatalf("未发送 ACK: %d 帧", len(stream.sentFrames()))
	}

	var got []map[string]string
	if err := json.Unmarshal(store.events[0].FieldCoverage, &got); err != nil {
		t.Fatalf("解析 field_coverage: %v (raw=%s)", err, store.events[0].FieldCoverage)
	}
	want := []map[string]string{
		{"field_path": "tool_input", "state": "not_observed", "reason": "hook 未提供"},
		{"field_path": "tool_name", "state": "observed", "reason": ""},
		{"field_path": "cwd", "state": "not_collected", "reason": ""},
		{"field_path": "permission", "state": "unknown", "reason": ""},
		{"field_path": "unset", "state": "unknown", "reason": ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("field_coverage = %#v，期望 %#v", got, want)
	}
	if store.events[1].FieldCoverage != nil {
		t.Fatalf("未上报覆盖时应为 nil，得到 %s", store.events[1].FieldCoverage)
	}
}

// TestHandleEventsAcksFullBatch 断言后端持续返回全量 ACK：acknowledged_through
// 为批次最大序号，accepted_event_ids 覆盖批次内所有事件（含重复事件语义），
// Agent 侧的安全游标计算不能把这个行为当成回归。
func TestHandleEventsAcksFullBatch(t *testing.T) {
	store := &recordingRuntimeStore{}
	srv := NewServer(nil, nil, nil, nil, store, nil)
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}
	batch := &agentv1.RuntimeEventBatch{Events: []*agentv1.RuntimeEvent{
		{EventId: "evt-a", Sequence: 11, AgentProduct: "codex", Surface: "cli", NativeEventName: "PreToolUse"},
		{EventId: "evt-b", Sequence: 12, AgentProduct: "codex", Surface: "cli", NativeEventName: "PostToolUse"},
	}}
	if err := srv.handleEvents(context.Background(), out, endpointInst(), &agentv1.AgentHello{InstallationId: "inst-1"}, batch); err != nil {
		t.Fatalf("handleEvents: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 || frames[0].GetAck() == nil {
		t.Fatalf("未发送 ACK: %d 帧", len(frames))
	}
	ack := frames[0].GetAck()
	if ack.GetAcknowledgedThroughSequence() != 12 {
		t.Fatalf("ack max=%d，期望 12", ack.GetAcknowledgedThroughSequence())
	}
	if got := ack.GetAcceptedEventIds(); !reflect.DeepEqual(got, []string{"evt-a", "evt-b"}) {
		t.Fatalf("accepted ids=%v", got)
	}
}

func TestSanitizeValueReplacesNUL(t *testing.T) {
	input := map[string]any{
		"stdout": "line1\x00line2",
		"nested": map[string]any{"text": "a\x00b"},
		"list":   []any{"x\x00y", 3},
	}
	out := sanitizeValue(input).(map[string]any)
	if strings.ContainsRune(out["stdout"].(string), '\x00') {
		t.Fatal("stdout 仍含 NUL")
	}
	if out["stdout"] != "line1�line2" {
		t.Fatalf("stdout = %q", out["stdout"])
	}
	nested := out["nested"].(map[string]any)
	if nested["text"] != "a�b" {
		t.Fatalf("nested = %q", nested["text"])
	}
	list := out["list"].([]any)
	if list[0] != "x�y" || list[1] != 3 {
		t.Fatalf("list = %#v", list)
	}
}

func TestSanitizeJSONBytes(t *testing.T) {
	raw := []byte(`{"a":"x\u0000y","b":"keep\\u0000literal"}`)
	out := sanitizeJSONBytes(raw)
	if strings.Contains(string(out), `\u0000y`) {
		t.Fatalf("NUL escape 未清理: %s", out)
	}
	if !strings.Contains(string(out), `\\u0000literal`) {
		t.Fatalf("字面量转义不应被改写: %s", out)
	}
	plain := []byte(`{"a":"ok"}`)
	if string(sanitizeJSONBytes(plain)) != string(plain) {
		t.Fatal("不含 NUL 的 JSON 不应被重新编码")
	}
}
