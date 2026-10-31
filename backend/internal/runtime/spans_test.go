package runtime

import (
	"encoding/json"
	"testing"
	"time"
)

var spanTestBase = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

// spanTestEvent 构造一个按秒递增的 StoredEvent；offset 同时用作 sequence。
func spanTestEvent(t *testing.T, id, name string, offset int, normalized map[string]any) StoredEvent {
	t.Helper()
	e := StoredEvent{
		EventID:         id,
		Sequence:        int64(offset),
		NativeEventName: name,
		ObservedAt:      spanTestBase.Add(time.Duration(offset) * time.Second),
	}
	if normalized != nil {
		raw, err := json.Marshal(normalized)
		if err != nil {
			t.Fatalf("marshal normalized fields: %v", err)
		}
		e.Normalized = raw
	}
	return e
}

func spanTestFind(t *testing.T, spans []Span, name string) Span {
	t.Helper()
	for _, s := range spans {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("span %q not found in %+v", name, spans)
	return Span{}
}

func spanTestAt(offset int) time.Time {
	return spanTestBase.Add(time.Duration(offset) * time.Second)
}

func TestBuildSpansFullTurn(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, map[string]any{"prompt": "do not leak this"}),
		spanTestEvent(t, "p1", "PreToolUse", 2, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}),
		spanTestEvent(t, "c1", "PostToolUse", 3, map[string]any{"tool_name": "Bash"}),
		spanTestEvent(t, "st1", "Stop", 4, nil),
		spanTestEvent(t, "e1", "SessionEnd", 5, nil),
	}

	spans := BuildSpans("sess-1", events, nil)
	if len(spans) != 3 {
		t.Fatalf("want 3 spans, got %d: %+v", len(spans), spans)
	}

	session := spanTestFind(t, spans, "session")
	if session.ID != "sess-1:session:s1" || session.TraceID != "sess-1" || session.SessionID != "sess-1" {
		t.Fatalf("unexpected session span identity: %+v", session)
	}
	if session.ParentID != "" || session.Status != spanStatusOK || session.Incomplete {
		t.Fatalf("unexpected session span state: %+v", session)
	}
	if !session.StartAt.Equal(spanTestAt(0)) || !session.EndAt.Equal(spanTestAt(5)) {
		t.Fatalf("unexpected session span time range: %+v", session)
	}

	turn := spanTestFind(t, spans, "turn")
	if turn.ID != "sess-1:turn:u1" || turn.ParentID != session.ID {
		t.Fatalf("unexpected turn span: %+v", turn)
	}
	if turn.Status != spanStatusOK || turn.Incomplete || !turn.EndAt.Equal(spanTestAt(4)) {
		t.Fatalf("unexpected turn span state: %+v", turn)
	}

	tool := spanTestFind(t, spans, "tool:Bash")
	if tool.ID != "sess-1:tool:p1" || tool.ParentID != turn.ID || tool.Kind != spanKindTool {
		t.Fatalf("unexpected tool span: %+v", tool)
	}
	if tool.Status != spanStatusOK || tool.Incomplete || !tool.EndAt.Equal(spanTestAt(3)) {
		t.Fatalf("unexpected tool span state: %+v", tool)
	}
	if tool.Attributes["tool_name"] != "Bash" || tool.Attributes["event_id"] != "p1" ||
		tool.Attributes["native_event_name"] != "PreToolUse" || tool.Attributes["source"] != spanAttrSource {
		t.Fatalf("unexpected tool span attributes: %+v", tool.Attributes)
	}
	for _, key := range []string{"prompt", "tool_input"} {
		if _, ok := tool.Attributes[key]; ok {
			t.Fatalf("tool span must not carry %q: %+v", key, tool.Attributes)
		}
	}
}

func TestBuildSpansMissingToolCloseMarksIncomplete(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, nil),
		spanTestEvent(t, "p1", "PreToolUse", 2, map[string]any{"tool_name": "Read"}),
		spanTestEvent(t, "st1", "Stop", 3, nil),
	}

	spans := BuildSpans("sess-1", events, nil)
	tool := spanTestFind(t, spans, "tool:Read")
	if !tool.Incomplete || tool.Status != spanStatusIncomplete {
		t.Fatalf("tool span without PostToolUse must be incomplete: %+v", tool)
	}
	if !tool.EndAt.Equal(spanTestAt(3)) {
		t.Fatalf("tool span should end at Stop time, got %v", tool.EndAt)
	}
	turn := spanTestFind(t, spans, "turn")
	if turn.Incomplete || turn.Status != spanStatusOK {
		t.Fatalf("turn span closed by Stop should be complete: %+v", turn)
	}
}

func TestBuildSpansParallelToolMatchIsLIFO(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "p1", "PreToolUse", 1, map[string]any{"tool_name": "Bash"}),
		spanTestEvent(t, "p2", "PreToolUse", 2, map[string]any{"tool_name": "Bash"}),
		spanTestEvent(t, "c1", "PostToolUse", 3, map[string]any{"tool_name": "Bash"}),
		spanTestEvent(t, "c2", "PostToolUse", 4, map[string]any{"tool_name": "Bash"}),
	}

	spans := BuildSpans("sess-1", events, nil)
	if len(spans) != 2 {
		t.Fatalf("want 2 tool spans, got %d: %+v", len(spans), spans)
	}

	first := spanTestFind(t, spans, "tool:Bash")
	// spanTestFind 返回按 StartAt 排序后的第一个，即 p1。
	if first.ID != "sess-1:tool:p1" {
		t.Fatalf("expected earlier tool span first, got %+v", first)
	}
	var second Span
	for _, s := range spans {
		if s.ID == "sess-1:tool:p2" {
			second = s
		}
	}
	if second.ID == "" {
		t.Fatalf("missing second tool span: %+v", spans)
	}
	if !second.EndAt.Equal(spanTestAt(3)) {
		t.Fatalf("latest open tool span must be closed by first PostToolUse, got end %v", second.EndAt)
	}
	if second.Incomplete {
		t.Fatalf("matched tool span must not be incomplete: %+v", second)
	}
	if !first.EndAt.Equal(spanTestAt(4)) {
		t.Fatalf("earlier tool span must be closed by second PostToolUse, got end %v", first.EndAt)
	}
	if first.Incomplete {
		t.Fatalf("matched tool span must not be incomplete: %+v", first)
	}
}

func TestBuildSpansSessionEndClosesOpenTurn(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, nil),
		spanTestEvent(t, "e1", "SessionEnd", 2, nil),
	}

	spans := BuildSpans("sess-1", events, nil)
	turn := spanTestFind(t, spans, "turn")
	if !turn.Incomplete || turn.Status != spanStatusIncomplete {
		t.Fatalf("turn span closed by SessionEnd must be incomplete: %+v", turn)
	}
	if !turn.EndAt.Equal(spanTestAt(2)) {
		t.Fatalf("turn span should end at SessionEnd, got %v", turn.EndAt)
	}
	session := spanTestFind(t, spans, "session")
	if session.Incomplete || session.Status != spanStatusOK {
		t.Fatalf("session span closed by SessionEnd should be complete: %+v", session)
	}
}

func TestBuildSpansDecisionPointSpan(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, nil),
		spanTestEvent(t, "p1", "PreToolUse", 2, map[string]any{"tool_name": "Bash"}),
	}
	decisions := []Decision{{
		EventID:         "p1",
		RuleID:          "rule-1",
		Action:          "deny",
		ControlPoint:    "PreToolUse",
		ExecutionStatus: "enforced",
		ObservedAt:      spanTestAt(2),
	}}

	spans := BuildSpans("sess-1", events, decisions)
	policy := spanTestFind(t, spans, "policy:deny")
	if policy.Kind != spanKindPolicy || policy.ID != "sess-1:policy:p1" {
		t.Fatalf("unexpected policy span: %+v", policy)
	}
	if !policy.StartAt.Equal(policy.EndAt) || !policy.StartAt.Equal(spanTestAt(2)) {
		t.Fatalf("policy span must be a point span: %+v", policy)
	}
	tool := spanTestFind(t, spans, "tool:Bash")
	if policy.ParentID != tool.ID {
		t.Fatalf("policy span should link to target event span %q, got %q", tool.ID, policy.ParentID)
	}
	if policy.Attributes["rule_id"] != "rule-1" ||
		policy.Attributes["action"] != "deny" ||
		policy.Attributes["control_point"] != "PreToolUse" ||
		policy.Attributes["execution_status"] != "enforced" ||
		policy.Attributes["source"] != spanAttrSource {
		t.Fatalf("unexpected policy span attributes: %+v", policy.Attributes)
	}
}

func TestBuildSpansEmptyIsNotNil(t *testing.T) {
	spans := BuildSpans("sess-1", nil, nil)
	if spans == nil {
		t.Fatal("BuildSpans must return an empty slice, not nil")
	}
	if len(spans) != 0 {
		t.Fatalf("want no spans, got %+v", spans)
	}
}
