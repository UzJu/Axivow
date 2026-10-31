package app

import (
	"testing"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestToProtoEventMapsNativeIDs 断言 spool 记录里的原生产品 ID 会映射到
// RuntimeEvent 的 native_agent_id / native_tool_id / native_schema_version，
// 不在 proto 转换中丢失。
func TestToProtoEventMapsNativeIDs(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID:             "evt-1",
		NativeEventName:     "PreToolUse",
		AgentProduct:        "codex",
		AdapterVersion:      "0.1.0",
		Surface:             "cli",
		NativeSessionID:     "sess-1",
		SessionSource:       "native",
		NativeAgentID:       "agent-1",
		NativeToolID:        "call-1",
		NativeSchemaVersion: "schema-1",
		Fields:              map[string]any{"tool_name": "Bash"},
	})
	if ev.NativeAgentId != "agent-1" || ev.NativeToolId != "call-1" {
		t.Fatalf("native agent/tool id = %q/%q", ev.NativeAgentId, ev.NativeToolId)
	}
	if ev.NativeSchemaVersion != "schema-1" {
		t.Fatalf("native schema version = %q", ev.NativeSchemaVersion)
	}
	if ev.NativeSessionId != "sess-1" || ev.SessionIdSource != "native" {
		t.Fatalf("session = %q/%q", ev.NativeSessionId, ev.SessionIdSource)
	}
	if ev.AgentProduct != "codex" {
		t.Fatalf("agent product = %q", ev.AgentProduct)
	}
}

// TestToProtoEventLeavesUnknownNativeIDsEmpty 断言产品未提供的原生 ID 保持为空，
// 不伪造值。
func TestToProtoEventLeavesUnknownNativeIDsEmpty(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID:         "evt-2",
		NativeEventName: "SessionStart",
		AgentProduct:    "codex",
		Surface:         "cli",
	})
	if ev.NativeAgentId != "" || ev.NativeToolId != "" || ev.NativeSchemaVersion != "" {
		t.Fatalf("未提供的 native id 应为空: %q/%q/%q",
			ev.NativeAgentId, ev.NativeToolId, ev.NativeSchemaVersion)
	}
}
