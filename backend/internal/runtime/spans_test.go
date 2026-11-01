package runtime

import (
	"encoding/json"
	"fmt"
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

// spanTestFindID 按 span ID 查找，避免同名 Span 的歧义。
func spanTestFindID(t *testing.T, spans []Span, id string) Span {
	t.Helper()
	for _, s := range spans {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("span %q not found in %+v", id, spans)
	return Span{}
}

// spanTestCodexEvent 构造带原生工具 ID 的 Codex 风格事件。
func spanTestCodexEvent(t *testing.T, id, name string, offset int, tool, toolID string) StoredEvent {
	t.Helper()
	var normalized map[string]any
	if tool != "" {
		normalized = map[string]any{"tool_name": tool}
	}
	e := spanTestEvent(t, id, name, offset, normalized)
	e.AgentProduct = "codex"
	e.NativeToolID = toolID
	return e
}

func TestBuildSpansForCodexInterruptClosesTurn(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, nil),
		spanTestEvent(t, "i1", "Interrupt", 2, nil),
	}

	spans := BuildSpansFor(ProfilesFor("codex"), SessionEnded, "sess-1", events, nil)
	turn := spanTestFind(t, spans, "turn")
	if turn.Status != spanStatusInterrupted || turn.Incomplete {
		t.Fatalf("turn closed by Interrupt must be interrupted: %+v", turn)
	}
	if !turn.EndAt.Equal(spanTestAt(2)) {
		t.Fatalf("turn should end at Interrupt time, got %v", turn.EndAt)
	}
}

func TestBuildSpansForCodexPermissionRequestIsPoint(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "pr1", "PermissionRequest", 1, nil),
	}

	spans := BuildSpansFor(ProfilesFor("codex"), SessionEnded, "sess-1", events, nil)
	if len(spans) != 1 {
		t.Fatalf("PermissionRequest must not produce a span, got %+v", spans)
	}
	if spans[0].Kind != spanKindSession {
		t.Fatalf("expected only the session span, got %+v", spans[0])
	}
}

func TestBuildSpansForUnknownEventIgnored(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "x1", "NotARegisteredEvent", 0, map[string]any{"tool_name": "Bash"}),
	}

	spans := BuildSpansFor(ProfilesFor("claude-code"), SessionEnded, "sess-1", events, nil)
	if spans == nil {
		t.Fatal("BuildSpansFor must return an empty slice, not nil")
	}
	if len(spans) != 0 {
		t.Fatalf("unknown event must not produce a span, got %+v", spans)
	}
}

func TestBuildSpansForActiveSessionMarksUnclosedRunning(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "u1", "UserPromptSubmit", 1, nil),
		spanTestEvent(t, "p1", "PreToolUse", 2, map[string]any{"tool_name": "Read"}),
	}

	spans := BuildSpansFor(ProfilesFor("claude-code"), SessionActive, "sess-1", events, nil)
	tool := spanTestFind(t, spans, "tool:Read")
	if tool.Status != spanStatusRunning || tool.Incomplete {
		t.Fatalf("unclosed tool in active session must be running: %+v", tool)
	}
	turn := spanTestFind(t, spans, "turn")
	if turn.Status != spanStatusRunning || turn.Incomplete {
		t.Fatalf("unclosed turn in active session must be running: %+v", turn)
	}
	session := spanTestFind(t, spans, "session")
	if session.Status != spanStatusRunning || session.Incomplete {
		t.Fatalf("unclosed session span in active session must be running: %+v", session)
	}
}

func TestBuildSpansForNativeToolIDPairing(t *testing.T) {
	events := []StoredEvent{
		spanTestCodexEvent(t, "p1", "PreToolUse", 1, "Bash", "call_1"),
		spanTestCodexEvent(t, "p2", "PreToolUse", 2, "Bash", "call_2"),
		spanTestCodexEvent(t, "c1", "PostToolUse", 3, "Bash", "call_1"),
		spanTestCodexEvent(t, "c2", "PostToolUse", 4, "Bash", "call_2"),
	}

	spans := BuildSpansFor(ProfilesFor("codex"), SessionEnded, "sess-1", events, nil)
	first := spanTestFindID(t, spans, "sess-1:tool:p1")
	if !first.EndAt.Equal(spanTestAt(3)) || first.Incomplete {
		t.Fatalf("call_1 must be closed by the call_1 PostToolUse: %+v", first)
	}
	if first.Attributes["pairing"] != spanPairingNativeID {
		t.Fatalf("expected native_id pairing, got %+v", first.Attributes)
	}
	second := spanTestFindID(t, spans, "sess-1:tool:p2")
	if !second.EndAt.Equal(spanTestAt(4)) || second.Incomplete {
		t.Fatalf("call_2 must be closed by the call_2 PostToolUse: %+v", second)
	}
	if second.Attributes["pairing"] != spanPairingNativeID {
		t.Fatalf("expected native_id pairing, got %+v", second.Attributes)
	}
}

func TestBuildSpansForDecisionEventSkippedButPolicySpanKept(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "s1", "SessionStart", 0, nil),
		spanTestEvent(t, "d1", "AxivowPolicyDecision", 1, nil),
	}
	decisions := []Decision{{
		EventID:    "d1",
		Action:     "allow",
		ObservedAt: spanTestAt(1),
	}}

	spans := BuildSpansFor(ProfilesFor("claude-code"), SessionEnded, "sess-1", events, decisions)
	if len(spans) != 2 {
		t.Fatalf("want session + policy span only, got %+v", spans)
	}
	for _, s := range spans {
		if s.ID == "sess-1:event:d1" {
			t.Fatalf("decision event must not produce an event span: %+v", s)
		}
	}
	policy := spanTestFindID(t, spans, "sess-1:policy:d1")
	if policy.Kind != spanKindPolicy || policy.Attributes["action"] != "allow" {
		t.Fatalf("unexpected policy span: %+v", policy)
	}
}

func TestBuildSpansForLargeSession(t *testing.T) {
	events := make([]StoredEvent, 0, 8002)
	next := func(id, name string, offset int) StoredEvent {
		e := spanTestEvent(t, id, name, offset, map[string]any{"tool_name": "Bash"})
		return e
	}
	offset := 0
	events = append(events, next("s", "SessionStart", offset))
	offset++
	const turns = 2000
	for i := 0; i < turns; i++ {
		events = append(events, next(fmt.Sprintf("u%d", i), "UserPromptSubmit", offset))
		offset++
		events = append(events, next(fmt.Sprintf("p%d", i), "PreToolUse", offset))
		offset++
		events = append(events, next(fmt.Sprintf("c%d", i), "PostToolUse", offset))
		offset++
		events = append(events, next(fmt.Sprintf("st%d", i), "Stop", offset))
		offset++
	}
	events = append(events, next("e", "SessionEnd", offset))

	spans := BuildSpansFor(ProfilesFor("claude-code"), SessionEnded, "sess-large", events, nil)
	if len(spans) != 1+turns*2 {
		t.Fatalf("want %d spans, got %d", 1+turns*2, len(spans))
	}
	if spans[0].Kind != spanKindSession || spans[0].Status != spanStatusOK {
		t.Fatalf("unexpected session span: %+v", spans[0])
	}
}

// spanTestCodexSubagent 构造带原生 agent_id 的 Codex 子代理事件。
func spanTestCodexSubagent(t *testing.T, id, name string, offset int, agentID string) StoredEvent {
	t.Helper()
	e := spanTestEvent(t, id, name, offset, nil)
	e.AgentProduct = "codex"
	e.NativeAgentID = agentID
	return e
}

// 并发子代理同时打开、后打开者先结束：结束事件必须按 agent_id 配对。
func TestBuildSpansForConcurrentSubagentsPairByAgentID(t *testing.T) {
	events := []StoredEvent{
		spanTestCodexSubagent(t, "a1", "SubagentStart", 1, "agent-a"),
		spanTestCodexSubagent(t, "b1", "SubagentStart", 2, "agent-b"),
		spanTestCodexSubagent(t, "b2", "SubagentStop", 3, "agent-b"),
		spanTestCodexSubagent(t, "a2", "SubagentStop", 4, "agent-a"),
	}

	spans := BuildSpansFor(ProfilesFor("codex"), SessionEnded, "sess-1", events, nil)
	a := spanTestFindID(t, spans, "sess-1:subagent:a1")
	b := spanTestFindID(t, spans, "sess-1:subagent:b1")
	if !b.EndAt.Equal(spanTestAt(3)) || b.Incomplete {
		t.Fatalf("agent-b 应由 b2 在第二秒闭合: %+v", b)
	}
	if !a.EndAt.Equal(spanTestAt(4)) || a.Incomplete {
		t.Fatalf("agent-a 应由 a2 在第三秒闭合: %+v", a)
	}
	if a.Attributes["pairing"] != spanPairingAgentID || b.Attributes["pairing"] != spanPairingAgentID {
		t.Fatalf("配对方式应为 native_agent_id: %+v / %+v", a.Attributes, b.Attributes)
	}
}

// 先打开的子代理先结束：只用 LIFO 会关闭错误的区间，必须按 agent_id 配对。
func TestBuildSpansForSubagentOutOfOrderPairing(t *testing.T) {
	events := []StoredEvent{
		spanTestCodexSubagent(t, "a1", "SubagentStart", 1, "agent-a"),
		spanTestCodexSubagent(t, "b1", "SubagentStart", 2, "agent-b"),
		spanTestCodexSubagent(t, "a2", "SubagentStop", 3, "agent-a"),
		spanTestCodexSubagent(t, "b2", "SubagentStop", 4, "agent-b"),
	}

	spans := BuildSpansFor(ProfilesFor("codex"), SessionEnded, "sess-1", events, nil)
	a := spanTestFindID(t, spans, "sess-1:subagent:a1")
	b := spanTestFindID(t, spans, "sess-1:subagent:b1")
	if !a.EndAt.Equal(spanTestAt(3)) || a.Incomplete {
		t.Fatalf("agent-a 应由 a2 闭合，LIFO 会错误地关闭 agent-b: %+v", a)
	}
	if !b.EndAt.Equal(spanTestAt(4)) || b.Incomplete {
		t.Fatalf("agent-b 应由 b2 闭合: %+v", b)
	}
}

// 结束事件没有原生 agent_id 时回退 LIFO，并记录配对方式。
func TestBuildSpansForSubagentEndWithoutIDFallsBackToLIFO(t *testing.T) {
	events := []StoredEvent{
		spanTestCodexSubagent(t, "a1", "SubagentStart", 1, "agent-a"),
		spanTestCodexSubagent(t, "b1", "SubagentStart", 2, "agent-b"),
		spanTestCodexSubagent(t, "x1", "SubagentStop", 3, ""),
		spanTestCodexSubagent(t, "x2", "SubagentStop", 4, ""),
	}

	spans := BuildSpansFor(ProfilesFor("codex"), SessionEnded, "sess-1", events, nil)
	a := spanTestFindID(t, spans, "sess-1:subagent:a1")
	b := spanTestFindID(t, spans, "sess-1:subagent:b1")
	if !b.EndAt.Equal(spanTestAt(3)) || b.Attributes["pairing"] != spanPairingLIFO {
		t.Fatalf("无 ID 时应 LIFO 关闭最近打开的子代理: %+v", b)
	}
	if !a.EndAt.Equal(spanTestAt(4)) || a.Attributes["pairing"] != spanPairingLIFO {
		t.Fatalf("无 ID 时的第二次结束应按 LIFO 关闭剩余子代理: %+v", a)
	}
}
