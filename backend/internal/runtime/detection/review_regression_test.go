package detection

import (
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Codex 压测发现的 S6/S7 回归。

// 模型更新不能把不可信事实（context / 工具结果）当作目标或约束的证据。
func TestStateUpdateRejectsUntrustedEvidence(t *testing.T) {
	facts := []Fact{
		{ID: "f1", RawEventID: "e1", Kind: FactPrompt},
		{ID: "f2", RawEventID: "e2", Kind: FactContext, Integrity: IntegrityToolUntrusted},
		{ID: "f3", RawEventID: "e3", Kind: FactToolResult, Integrity: IntegrityToolUntrusted},
	}
	state := DeriveState("s1", facts, nil)
	updated := ApplyStateUpdate(state, StateUpdate{
		Goals: []StateClaim{
			{Text: "user goal", EventID: "e1"},
			{Text: "skill goal", EventID: "e2"},
			{Text: "tool goal", EventID: "e3"},
		},
		Constraints: []StateClaim{
			{Text: "skill constraint", EventID: "e2"},
			{Text: "user constraint", EventID: "e1"},
		},
	}, facts)
	for _, goal := range updated.Goals {
		if goal.EventID != "e1" {
			t.Fatalf("不可信事实不得成为目标: %#v", goal)
		}
	}
	for _, constraint := range updated.Constraints {
		if constraint.EventID != "e1" {
			t.Fatalf("不可信事实不得成为约束: %#v", constraint)
		}
	}
	if len(updated.Goals) == 0 || len(updated.Constraints) == 0 {
		t.Fatalf("真实用户证据仍应被接受: %#v", updated)
	}
}

// Cursor 的 beforeTabFileRead 必须进入工具调用事实（历史上被拼写错误漏掉）。
func TestBeforeTabFileReadProducesToolCall(t *testing.T) {
	events := []runtime.StoredEvent{{
		EventID: "e1", AgentProduct: "cursor", NativeEventName: "beforeTabFileRead",
		Normalized: []byte(`{"tool_name":"Read","tool_input":{"file_path":"/tmp/a"}}`),
		ObservedAt: time.Now().UTC(),
	}}
	facts, reasons := ExtractFacts("s1", events, 10)
	if len(reasons) != 0 {
		t.Fatalf("beforeTabFileRead 不应是 unsupported: %v", reasons)
	}
	if len(facts) == 0 || facts[0].Kind != FactToolCall {
		t.Fatalf("facts = %#v", facts)
	}
}

// DSH 的 assistant/message 输出不得成为用户输入（来源必须是助手）。
func TestDSHAssistantMessageIsNotUserInput(t *testing.T) {
	events := []runtime.StoredEvent{{
		EventID: "e1", AgentProduct: "deepseek-harness", NativeEventName: "assistant/message",
		Normalized: []byte(`{"output":"这是助手输出"}`), ObservedAt: time.Now().UTC(),
	}}
	facts, _ := ExtractFacts("s1", events, 10)
	if len(facts) == 0 {
		t.Fatal("缺少事实")
	}
	if facts[0].Kind == FactPrompt || facts[0].Actor == ActorUser {
		t.Fatalf("助手输出不得成为用户事实: %#v", facts[0])
	}
	if !strings.Contains(facts[0].Data.Excerpt, "助手输出") {
		t.Fatalf("助手输出正文应保留: %#v", facts[0])
	}
}
