package hermes

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestDecisionLabelsForHermes 断言执行状态只表达「已提交」，绝不使用 enforced。
func TestDecisionLabelsForHermes(t *testing.T) {
	cases := []struct {
		name       string
		decision   runtime.Decision
		wantAction string
		wantStatus string
	}{
		{"deny", runtime.Decision{Action: runtime.ActionDeny}, "denied", "emitted_deny"},
		{"redact", runtime.Decision{Action: runtime.ActionRedact}, "redacted", "emitted_redact"},
		{"would-block", runtime.Decision{Action: runtime.ActionAllow, WouldAction: runtime.ActionDeny}, "would_block", "not_applied"},
		{"unapplied-redact", runtime.Decision{Action: runtime.ActionAllow, WouldAction: runtime.ActionRedact}, "would_redact", "not_applied"},
		{"detected", runtime.Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := decisionLabels(tc.decision)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("labels = (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("Hermes 不得声称策略已生效")
			}
		})
	}
}

// testRuntimeEvent 构造一个已脱敏、字段完整的运行时事件。
func testRuntimeEvent() adapter.RuntimeEvent {
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface("cli"),
		NativeEventName: eventPreToolCall,
		NativeSessionID: fixtureSessionID,
		NativeToolID:    fixtureToolCallID,
		Fields: map[string]any{
			"tool_name":      toolTerminal,
			"tool_input":     map[string]any{"command": "fixture-tool"},
			dlpMetadataField: map[string]any{"categories": []string{"secret.api_key"}, "scrubbed": true, "applied": true},
		},
		Raw: []byte(`{"hook_event_name":"pre_tool_call"}`),
	}
}

// TestRecordHookEventsWritesObservationAndDecision 断言观测事件与策略决定的
// 字段映射，以及 target_event_id 关联。
func TestRecordHookEventsWritesObservationAndDecision(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	e := HookEvent{HookEventName: eventPreToolCall, SessionID: fixtureSessionID}
	ev := testRuntimeEvent()
	coverage := []runtime.FieldCoverage{{Path: "tool_name", State: runtime.CoverageObserved}}
	originalFields := len(ev.Fields)

	err := recordHookEvents(spool, "inst-test", e, ev, runtime.Decision{
		Action: runtime.ActionDeny, RuleID: "rule-1", Reason: "命中策略规则：rule-1",
	}, nil, coverage, "policy-v7")
	if err != nil {
		t.Fatalf("recordHookEvents: %v", err)
	}
	if len(ev.Fields) != originalFields {
		t.Fatal("recordHookEvents 不应修改调用方的 Fields")
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写入两条记录，实际 %d", len(records))
	}
	obs := records[0]
	if obs.NativeEventName != eventPreToolCall || obs.AgentProduct != productID {
		t.Fatalf("观测事件标识错误: %+v", obs)
	}
	if obs.NativeToolID != fixtureToolCallID || obs.NativeSessionID != fixtureSessionID {
		t.Fatalf("原生 ID 映射错误: %+v", obs)
	}
	if obs.SessionSource != sessionSourcePayload {
		t.Fatalf("session source = %q", obs.SessionSource)
	}
	if string(obs.Raw) != string(ev.Raw) {
		t.Fatalf("Raw = %s，期望 %s", obs.Raw, ev.Raw)
	}
	if len(obs.Coverage) != 1 || obs.Coverage[0] != coverage[0] {
		t.Fatalf("coverage 未透传: %+v", obs.Coverage)
	}

	dec := records[1]
	if dec.NativeEventName != policyDecisionEventName {
		t.Fatalf("第二条记录应为策略决定: %+v", dec)
	}
	if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("决策标签错误: %v", dec.Fields)
	}
	if dec.Fields["rule_id"] != "rule-1" || dec.Fields["control_point"] != eventPreToolCall {
		t.Fatalf("决策字段错误: %v", dec.Fields)
	}
	if dec.Fields["policy_version"] != "policy-v7" {
		t.Fatalf("policy_version = %v", dec.Fields["policy_version"])
	}
	if dec.Fields["target_event_id"] != obs.EventID {
		t.Fatalf("target_event_id = %v，期望 %q", dec.Fields["target_event_id"], obs.EventID)
	}
	if detected, ok := dec.Fields["detected"].([]any); !ok || !reflect.DeepEqual(detected, []any{"secret.api_key"}) {
		t.Fatalf("detected = %#v", dec.Fields["detected"])
	}
}

// TestRecordHookEventsNoRuleWritesObservationOnly 断言未命中规则时只写观测事件。
func TestRecordHookEventsNoRuleWritesObservationOnly(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	e := HookEvent{HookEventName: eventPreToolCall}
	if err := recordHookEvents(spool, "inst-test", e, testRuntimeEvent(), runtime.Decision{}, nil, nil, "policy-v7"); err != nil {
		t.Fatalf("recordHookEvents: %v", err)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 || records[0].NativeEventName != eventPreToolCall {
		t.Fatalf("未命中规则时应只写观测事件: %+v", records)
	}
}

// TestRecordHookEventsEmptySpoolPathNoops 断言 spoolPath 为空时不创建文件。
func TestRecordHookEventsEmptySpoolPathNoops(t *testing.T) {
	if err := recordHookEvents("", "inst-test", HookEvent{}, testRuntimeEvent(), runtime.Decision{Action: runtime.ActionDeny, RuleID: "r"}, nil, nil, "policy-v7"); err != nil {
		t.Fatalf("recordHookEvents: %v", err)
	}
}

// TestRecordHookGapWritesFixedReason 断言核心侧覆盖缺口只写固定 reason 与覆盖
// 声明，事件名缺失时记为 unknown，且不含任何载荷字段。
func TestRecordHookGapWritesFixedReason(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordHookGap(spool, "inst-test", "", "输入超过 1 MiB 上限"); err != nil {
		t.Fatalf("RecordHookGap: %v", err)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("应写入一条覆盖缺口: %+v", records)
	}
	rec := records[0]
	if rec.NativeEventName != eventNameUnknown || rec.AgentProduct != productID {
		t.Fatalf("缺口标识错误: %+v", rec)
	}
	if len(rec.Fields) != 0 {
		t.Fatalf("缺口不得携带字段: %v", rec.Fields)
	}
	if len(rec.Coverage) != 1 || rec.Coverage[0].Path != nativePayloadField ||
		rec.Coverage[0].State != runtime.CoverageNotCollected || rec.Coverage[0].Reason != "输入超过 1 MiB 上限" {
		t.Fatalf("缺口覆盖声明错误: %+v", rec.Coverage)
	}

	// 提供事件名时原样记录。
	spool2 := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordHookGap(spool2, "inst-test", eventPreToolCall, "读取输入失败"); err != nil {
		t.Fatalf("RecordHookGap: %v", err)
	}
	if got := readSpoolRecords(t, spool2)[0].NativeEventName; got != eventPreToolCall {
		t.Fatalf("native_event_name = %q", got)
	}
}

// TestRecordCoverageGapOmitsPayload 断言覆盖缺口只记录原因与固定文案。
func TestRecordCoverageGapOmitsPayload(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	recordCoverageGap(spool, "inst-test", gapReasonUnparseable, "Hermes Hook 输入不是有效 JSON",
		[]runtime.FieldCoverage{{Path: nativePayloadField, State: runtime.CoverageNotCollected}})
	records := readSpoolRecords(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("应写入一条覆盖缺口: %+v", records)
	}
	if _, ok := records[0].Fields["_axivow_truncated"]; ok {
		t.Fatalf("非超限缺口不应标记截断: %v", records[0].Fields)
	}
	if records[0].AgentProduct != productID {
		t.Fatalf("agent_product = %q", records[0].AgentProduct)
	}
	if _, err := os.Stat(spool); err != nil {
		t.Fatalf("spool 文件应存在: %v", err)
	}
}
