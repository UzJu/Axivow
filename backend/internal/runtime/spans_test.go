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

	spans := BuildSpans("claude-code", "sess-1", events, nil)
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

	spans := BuildSpans("claude-code", "sess-1", events, nil)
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

	spans := BuildSpans("claude-code", "sess-1", events, nil)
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

	spans := BuildSpans("claude-code", "sess-1", events, nil)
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

	spans := BuildSpans("claude-code", "sess-1", events, decisions)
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
	spans := BuildSpans("claude-code", "sess-1", nil, nil)
	if spans == nil {
		t.Fatal("BuildSpans must return an empty slice, not nil")
	}
	if len(spans) != 0 {
		t.Fatalf("want no spans, got %+v", spans)
	}
}

// spanTestEventIDs builds an event with product-native identifiers.
func spanTestEventIDs(t *testing.T, id, name string, offset int, normalized map[string]any, agentID, toolID string) StoredEvent {
	t.Helper()
	e := spanTestEvent(t, id, name, offset, normalized)
	e.NativeAgentID = agentID
	e.NativeToolID = toolID
	return e
}

// TestBuildSpansCursorPairsToolsByNativeID proves Cursor tools pair by
// tool_use_id, not by LIFO event order: the first tool closes first even though
// both tools share the same tool_name.
func TestBuildSpansCursorPairsToolsByNativeID(t *testing.T) {
	events := []StoredEvent{
		spanTestEventIDs(t, "s0", "sessionStart", 0, nil, "", ""),
		spanTestEventIDs(t, "u1", "beforeSubmitPrompt", 1, nil, "", ""),
		spanTestEventIDs(t, "p1", "preToolUse", 2, map[string]any{"tool_name": "Shell"}, "", "tool-1"),
		spanTestEventIDs(t, "p2", "preToolUse", 3, map[string]any{"tool_name": "Shell"}, "", "tool-2"),
		spanTestEventIDs(t, "c1", "postToolUse", 4, map[string]any{"tool_name": "Shell"}, "", "tool-1"),
		spanTestEventIDs(t, "c2", "postToolUse", 5, map[string]any{"tool_name": "Shell"}, "", "tool-2"),
		spanTestEventIDs(t, "st", "stop", 6, map[string]any{"status": "completed"}, "", ""),
		spanTestEventIDs(t, "s1", "sessionEnd", 7, nil, "", ""),
	}

	spans := BuildSpans("cursor", "sess-1", events, nil)
	if len(spans) != 4 {
		t.Fatalf("want session+turn+2 tools = 4 spans, got %d: %+v", len(spans), spans)
	}

	session := spanTestFind(t, spans, "session")
	if session.Status != spanStatusOK || session.Incomplete || !session.EndAt.Equal(spanTestAt(7)) {
		t.Fatalf("unexpected cursor session span: %+v", session)
	}
	turn := spanTestFind(t, spans, "turn")
	if turn.ID != "sess-1:turn:u1" || turn.ParentID != session.ID {
		t.Fatalf("unexpected cursor turn span: %+v", turn)
	}
	if turn.Status != spanStatusOK || turn.Incomplete || !turn.EndAt.Equal(spanTestAt(6)) {
		t.Fatalf("cursor turn must close at stop: %+v", turn)
	}

	var first, second Span
	for _, s := range spans {
		switch s.ID {
		case "sess-1:tool:p1":
			first = s
		case "sess-1:tool:p2":
			second = s
		}
	}
	if !first.EndAt.Equal(spanTestAt(4)) || first.Incomplete || first.Status != spanStatusOK {
		t.Fatalf("tool-1 must close by matching tool_use_id at 4: %+v", first)
	}
	if !second.EndAt.Equal(spanTestAt(5)) || second.Incomplete || second.Status != spanStatusOK {
		t.Fatalf("tool-2 must close by matching tool_use_id at 5: %+v", second)
	}
	if first.Attributes[spanAttrPairing] != spanPairingNativeID || first.Attributes[spanAttrNativeToolID] != "tool-1" {
		t.Fatalf("unexpected tool pairing attributes: %+v", first.Attributes)
	}
}

// TestBuildSpansCursorMissingToolIDFallsBackAndMarksUnknown covers both a
// missing end id and an unmatched end id: neither may claim native-id pairing.
func TestBuildSpansCursorMissingToolIDFallsBackAndMarksUnknown(t *testing.T) {
	events := []StoredEvent{
		spanTestEventIDs(t, "p1", "preToolUse", 1, map[string]any{"tool_name": "Read"}, "", ""),
		spanTestEventIDs(t, "c1", "postToolUse", 2, map[string]any{"tool_name": "Read"}, "", "tool-x"),
		spanTestEventIDs(t, "p2", "preToolUse", 3, map[string]any{"tool_name": "Grep"}, "", "tool-2"),
		spanTestEventIDs(t, "c2", "postToolUse", 4, map[string]any{"tool_name": "Grep"}, "", ""),
	}

	spans := BuildSpans("cursor", "sess-1", events, nil)
	for _, id := range []string{"sess-1:tool:p1", "sess-1:tool:p2"} {
		var span Span
		for _, s := range spans {
			if s.ID == id {
				span = s
			}
		}
		if span.ID == "" {
			t.Fatalf("missing span %s: %+v", id, spans)
		}
		if span.Incomplete || span.Status != spanStatusOK {
			t.Fatalf("%s should be paired by event order: %+v", id, span)
		}
		if span.Attributes[spanAttrPairing] != spanPairingUnknown {
			t.Fatalf("%s must mark event-order fallback as unknown: %+v", id, span.Attributes)
		}
	}
}

// TestBuildSpansCursorSubagentPairing proves subagents match by subagent_id
// when present; a stop without the id falls back to event order and marks the
// result unknown.
func TestBuildSpansCursorSubagentPairing(t *testing.T) {
	events := []StoredEvent{
		spanTestEventIDs(t, "a1", "subagentStart", 1, nil, "sub-1", ""),
		spanTestEventIDs(t, "a2", "subagentStart", 2, nil, "sub-2", ""),
		spanTestEventIDs(t, "z1", "subagentStop", 3, nil, "", ""),
		spanTestEventIDs(t, "z2", "subagentStop", 4, nil, "sub-1", ""),
	}

	spans := BuildSpans("cursor", "sess-1", events, nil)
	var first, second Span
	for _, s := range spans {
		switch s.ID {
		case "sess-1:subagent:a1":
			first = s
		case "sess-1:subagent:a2":
			second = s
		}
	}
	if !second.EndAt.Equal(spanTestAt(3)) || second.Attributes[spanAttrPairing] != spanPairingUnknown {
		t.Fatalf("subagent without id must close by event order and mark unknown: %+v", second)
	}
	if !first.EndAt.Equal(spanTestAt(4)) || first.Attributes[spanAttrPairing] != spanPairingNativeID {
		t.Fatalf("subagent sub-1 must close by subagent_id at 4: %+v", first)
	}
	if first.Attributes[spanAttrNativeAgentID] != "sub-1" {
		t.Fatalf("subagent id attribute = %v", first.Attributes[spanAttrNativeAgentID])
	}
}

// TestBuildSpansCursorSubagentStopError proves subagentStop.status=error is
// reflected on the subagent span instead of being reported as ok.
func TestBuildSpansCursorSubagentStopError(t *testing.T) {
	events := []StoredEvent{
		spanTestEventIDs(t, "a1", "subagentStart", 1, nil, "", ""),
		spanTestEventIDs(t, "z1", "subagentStop", 2, map[string]any{"status": "error"}, "", ""),
	}
	spans := BuildSpans("cursor", "sess-1", events, nil)
	subagent := spanTestFind(t, spans, "subagent")
	if subagent.Status != spanStatusError || subagent.Incomplete {
		t.Fatalf("subagentStop.status=error 应标为 error: %+v", subagent)
	}
	if !subagent.EndAt.Equal(spanTestAt(2)) {
		t.Fatalf("subagent end = %v，期望 2", subagent.EndAt)
	}
}

// TestBuildSpansUnknownProductDegradesToPolicySpans proves an unregistered
// product is not rejected and does not inherit another product's event names:
// only decision point spans remain.
func TestBuildSpansUnknownProductDegradesToPolicySpans(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s0", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, nil),
		spanTestEvent(t, "p1", "PreToolUse", 2, map[string]any{"tool_name": "Bash"}),
		spanTestEvent(t, "st", "Stop", 3, nil),
	}
	decisions := []Decision{{
		EventID: "p1", Action: "deny", ObservedAt: spanTestAt(2),
	}}

	spans := BuildSpans("unregistered-agent", "sess-1", events, decisions)
	if len(spans) != 1 {
		t.Fatalf("unknown product must only emit policy spans, got %+v", spans)
	}
	if spans[0].Kind != spanKindPolicy || spans[0].Name != "policy:deny" {
		t.Fatalf("unexpected degraded span: %+v", spans[0])
	}
}

func TestRegisterSpanProfile(t *testing.T) {
	RegisterSpanProfile("test-product", SpanProfile{
		TurnStart:           []string{"begin"},
		TurnEnd:             []string{"finish"},
		ToolStart:           []string{"call"},
		ToolEnd:             []string{"done"},
		PairToolsByNativeID: true,
	})
	t.Cleanup(func() { RegisterSpanProfile("test-product", SpanProfile{}) })

	events := []StoredEvent{
		spanTestEventIDs(t, "u1", "begin", 1, nil, "", ""),
		spanTestEventIDs(t, "p1", "call", 2, map[string]any{"tool_name": "fetch"}, "", "call-1"),
		spanTestEventIDs(t, "c1", "done", 3, map[string]any{"tool_name": "fetch"}, "", "call-1"),
		spanTestEventIDs(t, "t1", "finish", 4, nil, "", ""),
	}
	spans := BuildSpans("test-product", "sess-1", events, nil)
	turn := spanTestFind(t, spans, "turn")
	if !turn.EndAt.Equal(spanTestAt(4)) || turn.Incomplete {
		t.Fatalf("custom turn profile not applied: %+v", turn)
	}
	tool := spanTestFind(t, spans, "tool:fetch")
	if !tool.EndAt.Equal(spanTestAt(3)) || tool.Incomplete {
		t.Fatalf("custom tool profile not applied: %+v", tool)
	}
}
