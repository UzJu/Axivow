package kilocode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestEventRecordShapeAndIdentity 断言 spool 只写 normalize 白名单字段、保留原生
// ID 与 schema 版本，并且 Kilo 事件永不保存原始载荷。
func TestEventRecordShapeAndIdentity(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "tool_after.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	observed := mustFindEvent(t, readSpoolRecords(t, spool), eventToolAfter)
	if observed.Raw != nil {
		t.Fatal("Kilo 事件记录 Raw 必须为 nil")
	}
	if observed.AgentProduct != productID || observed.Surface != "cli" {
		t.Fatalf("product/surface = %q/%q", observed.AgentProduct, observed.Surface)
	}
	if observed.NativeSessionID != fixtureSessionID || observed.NativeToolID != fixtureToolCall {
		t.Fatalf("原生 ID = %q/%q", observed.NativeSessionID, observed.NativeToolID)
	}
	if observed.SessionSource != "native" || observed.NativeSchemaVersion != fixtureSchema {
		t.Fatalf("session source/schema = %q/%q", observed.SessionSource, observed.NativeSchemaVersion)
	}

	known := make(map[string]bool)
	for _, name := range runtime.KnownFieldNamesFor(productID) {
		known[name] = true
	}
	for key := range observed.Fields {
		if strings.HasPrefix(key, "_axivow_") {
			// Axivow 自有元数据不属于原生字段集，但必须带固定前缀。
			continue
		}
		if !known[key] {
			t.Fatalf("spool 出现白名单外字段 %q: %v", key, observed.Fields)
		}
	}
}

// TestDecisionWriterShapes 断言 axivow.kilocode.decision/v1 的字段始终存在，
// allow 时 args/output 为 null。
func TestDecisionWriterShapes(t *testing.T) {
	cases := []struct {
		name     string
		decision Decision
		want     string
	}{
		{name: "allow", decision: allowDecision(), want: "allow"},
		{name: "deny", decision: Decision{Schema: decisionSchema, Decision: "deny", Reason: "命中规则", RuleID: "rule-1"}, want: "deny"},
		{name: "redact", decision: Decision{Schema: decisionSchema, Decision: "redact", Reason: "脱敏", RuleID: "rule-1", Args: map[string]any{"command": "[REDACTED]"}}, want: "redact"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buffer bytes.Buffer
			if err := writeDecision(&buffer, tc.decision); err != nil {
				t.Fatalf("writeDecision: %v", err)
			}
			var document map[string]any
			dec := json.NewDecoder(bytes.NewReader(buffer.Bytes()))
			dec.UseNumber()
			if err := dec.Decode(&document); err != nil {
				t.Fatalf("解析决策: %v", err)
			}
			if document["schema"] != decisionSchema || document["decision"] != tc.want {
				t.Fatalf("决策文档 = %v", document)
			}
			for _, key := range []string{"reason", "rule_id", "args", "output"} {
				if _, exists := document[key]; !exists {
					t.Fatalf("决策缺少字段 %q: %v", key, document)
				}
			}
			if tc.want == "allow" && (document["args"] != nil || document["output"] != nil) {
				t.Fatalf("allow 的 args/output 必须为 null: %v", document)
			}
		})
	}
}

// TestCoverageGapIsSelfContained 断言覆盖缺口只含固定原因与说明，不含 payload。
func TestCoverageGapIsSelfContained(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	recordCoverageGap(spool, gapReasonUnparseable, gapDetailUnparseable, "kilocode-inst-test", coverageGapContext{})
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("应写一条缺口，实际 %d", len(records))
	}
	gap := records[0]
	if gap.NativeEventName != coverageGapEventName || gap.AgentProduct != productID {
		t.Fatalf("缺口记录 = %+v", gap)
	}
	if gap.Raw != nil {
		t.Fatal("缺口不得保存原始载荷")
	}
	if len(gap.Fields) != 2 || gap.Fields["reason"] != gapReasonUnparseable {
		t.Fatalf("缺口字段 = %v", gap.Fields)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"raw"`) {
		t.Fatalf("缺口 JSONL 不应有 raw 字段: %s", data)
	}
}

// TestHeartbeatAccumulatesDroppedEventsAndFallbacks 断言本地丢弃递增而插件累计
// 诊断取较大值，不会因后续 0 值清零。
func TestHeartbeatAccumulatesDroppedEventsAndFallbacks(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	event := HookEvent{
		Event:         eventPluginLoaded,
		Surface:       "vs-code",
		PluginVersion: fixtureVersion,
		Diagnostics:   Diagnostics{ObserveDropped: 5, FallbackFailures: 3},
	}
	updateRuntimeHeartbeat(spool, event, 0)
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.DroppedEvents != 5 || heartbeat.FallbackFailures != 3 {
		t.Fatalf("计数 = %d/%d", heartbeat.DroppedEvents, heartbeat.FallbackFailures)
	}
	if heartbeat.Surface != "vs-code" {
		t.Fatalf("surface = %q", heartbeat.Surface)
	}

	updateRuntimeHeartbeat(spool, event, 2)
	heartbeat, err = readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.DroppedEvents != 7 {
		t.Fatalf("本地丢弃应累加: %d", heartbeat.DroppedEvents)
	}
	if heartbeat.FallbackFailures != 3 {
		t.Fatalf("fallback 计数被错误清零: %d", heartbeat.FallbackFailures)
	}
}

// TestObservedAtFallback 断言无法解析的时间退回本机时间而不是零值。
func TestObservedAtFallback(t *testing.T) {
	parsed := observedAt(HookEvent{ObservedAt: "2026-10-31T00:00:05Z"})
	if parsed.UTC().Format(time.RFC3339) != "2026-10-31T00:00:05Z" {
		t.Fatalf("observedAt = %v", parsed)
	}
	fallback := observedAt(HookEvent{ObservedAt: "not-a-time"})
	if fallback.IsZero() || time.Since(fallback) > time.Minute {
		t.Fatalf("非法时间应退回本机时间: %v", fallback)
	}
}
