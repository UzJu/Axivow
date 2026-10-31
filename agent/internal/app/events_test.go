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

// TestTaskStartCreatesRun 断言 Cline 的 TaskStart 开启新 run：同一会话后续事件
// 复用该 run，新的 TaskStart 再开新 run；TaskComplete 不自行新建 run。
func TestTaskStartCreatesRun(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	start := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-start", NativeEventName: "TaskStart",
		AgentProduct: "cline", NativeSessionID: "task-1", SessionSource: "native",
	})
	if start.SessionRunId == "" {
		t.Fatal("TaskStart 必须创建 run")
	}
	next := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-next", NativeEventName: "PreToolUse",
		AgentProduct: "cline", NativeSessionID: "task-1", SessionSource: "native",
	})
	if next.SessionRunId != start.SessionRunId {
		t.Fatalf("同一会话应复用 run：%q != %q", next.SessionRunId, start.SessionRunId)
	}
	restart := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-restart", NativeEventName: "TaskStart",
		AgentProduct: "cline", NativeSessionID: "task-1", SessionSource: "native",
	})
	if restart.SessionRunId == start.SessionRunId {
		t.Fatal("新的 TaskStart 必须开启新 run")
	}
	complete := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-complete", NativeEventName: "TaskComplete",
		AgentProduct: "cline", NativeSessionID: "task-2", SessionSource: "native",
	})
	if complete.SessionRunId != "" {
		t.Fatalf("TaskComplete 不应自行新建 run: %q", complete.SessionRunId)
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
