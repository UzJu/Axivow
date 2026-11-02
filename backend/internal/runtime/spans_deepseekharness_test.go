package runtime

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func harnessSpanEvent(eventID, name, runID, toolID string, at time.Time, fields map[string]any) StoredEvent {
	var normalized json.RawMessage
	if fields != nil {
		normalized, _ = json.Marshal(fields)
	}
	return StoredEvent{
		EventID:         eventID,
		AgentProduct:    "deepseek-harness",
		NativeEventName: name,
		SessionRunID:    runID,
		NativeToolID:    toolID,
		ObservedAt:      at,
		Normalized:      normalized,
	}
}

func harnessSpans(t *testing.T, status SessionStatus, events []StoredEvent) []Span {
	t.Helper()
	return BuildSpansFor(ProfilesFor("deepseek-harness"), status, "sess-1", events, nil)
}

func spansNamed(spans []Span, kind string) []Span {
	var out []Span
	for _, span := range spans {
		if span.Kind == kind {
			out = append(out, span)
		}
	}
	return out
}

func TestHarnessToolResultPairsByRunAndNativeID(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []StoredEvent{
		harnessSpanEvent("a0", HarnessAgentCreated, "run-a", "", base, nil),
		harnessSpanEvent("a1", "tool/call", "run-a", "call-1", base.Add(time.Second), map[string]any{"tool_name": "bash"}),
		harnessSpanEvent("b0", HarnessAgentCreated, "run-b", "", base.Add(2*time.Second), nil),
		harnessSpanEvent("b1", "tool/call", "run-b", "call-1", base.Add(3*time.Second), map[string]any{"tool_name": "bash"}),
		// run A 的结果在 run B 开始后才到达。
		harnessSpanEvent("a2", "tool/result", "run-a", "call-1", base.Add(4*time.Second), map[string]any{"tool_status": "ok", "tool_name": "bash"}),
	}
	spans := harnessSpans(t, SessionResumed, events)
	tools := spansNamed(spans, spanKindTool)
	if len(tools) != 2 {
		t.Fatalf("expected two tool intervals, got %d", len(tools))
	}
	for _, tool := range tools {
		switch {
		case strings.Contains(tool.ID, ":run:run-a:"):
			if tool.Status != spanStatusOK {
				t.Fatalf("run A's tool must close with its own result, got %s", tool.Status)
			}
		case strings.Contains(tool.ID, ":run:run-b:"):
			if tool.Status != spanStatusRunning {
				t.Fatalf("run A's late result must not close run B's tool, got %s", tool.Status)
			}
		default:
			t.Fatalf("tool span must carry run identity: %s", tool.ID)
		}
	}
	// 节点 ID 必须带 run 作用域，不能把两个 run 的同名工具聚合成一个节点。
	if tools[0].ID == tools[1].ID {
		t.Fatalf("tool span ids must include run identity: %s", tools[0].ID)
	}
}

func TestKnownDifferentIDsNeverPairByName(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []StoredEvent{
		harnessSpanEvent("a0", HarnessAgentCreated, "run-a", "", base, nil),
		harnessSpanEvent("a1", "tool/call", "run-a", "call-1", base.Add(time.Second), map[string]any{"tool_name": "bash"}),
		harnessSpanEvent("a2", "tool/result", "run-a", "call-2", base.Add(2*time.Second), map[string]any{"tool_status": "ok", "tool_name": "bash"}),
	}
	tools := spansNamed(harnessSpans(t, SessionActive, events), spanKindTool)
	if len(tools) != 1 {
		t.Fatalf("expected one tool interval, got %d", len(tools))
	}
	if tools[0].Status != spanStatusRunning {
		t.Fatalf("a result with a different native id must not close this tool, got %s", tools[0].Status)
	}
	if _, paired := tools[0].Attributes["pairing"]; paired {
		t.Fatal("an unpaired tool must not record a pairing method")
	}
}

func TestHarnessErrorResultIsNotOK(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []StoredEvent{
		harnessSpanEvent("a0", HarnessAgentCreated, "run-a", "", base, nil),
		harnessSpanEvent("a1", "tool/call", "run-a", "call-1", base.Add(time.Second), map[string]any{"tool_name": "bash"}),
		harnessSpanEvent("a2", "tool/result", "run-a", "call-1", base.Add(2*time.Second), map[string]any{"tool_status": "error", "tool_name": "bash"}),
	}
	tools := spansNamed(harnessSpans(t, SessionEnded, events), spanKindTool)
	if len(tools) != 1 || tools[0].Status != spanStatusError {
		t.Fatalf("expected an error tool span, got %+v", tools)
	}
}

func TestHarnessResumeTurnNumbersStaySeparate(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []StoredEvent{
		harnessSpanEvent("a0", HarnessAgentCreated, "run-a", "", base, nil),
		harnessSpanEvent("a1", "turn/start", "run-a", "", base.Add(time.Second), map[string]any{"turn": 1}),
		harnessSpanEvent("a2", "turn/end", "run-a", "", base.Add(2*time.Second), nil),
		harnessSpanEvent("a3", HarnessAgentDisposed, "run-a", "", base.Add(3*time.Second), nil),
		harnessSpanEvent("b0", HarnessAgentCreated, "run-b", "", base.Add(4*time.Second), nil),
		harnessSpanEvent("b1", "turn/start", "run-b", "", base.Add(5*time.Second), map[string]any{"turn": 1}),
	}
	turns := spansNamed(harnessSpans(t, SessionActive, events), spanKindTurn)
	if len(turns) != 2 {
		t.Fatalf("each run's turn 1 must stay separate, got %d", len(turns))
	}
	if turns[0].ID == turns[1].ID {
		t.Fatal("turn span ids must include run identity")
	}
}

func TestHarnessRunsMergeUnderOneSessionRoot(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []StoredEvent{
		harnessSpanEvent("a0", HarnessAgentCreated, "run-a", "", base, nil),
		harnessSpanEvent("a1", HarnessAgentDisposed, "run-a", "", base.Add(time.Minute), nil),
		harnessSpanEvent("b0", HarnessAgentCreated, "run-b", "", base.Add(2*time.Minute), nil),
	}
	spans := harnessSpans(t, SessionActive, events)
	roots := 0
	var root Span
	for _, span := range spans {
		if span.Kind != spanKindSession {
			continue
		}
		if span.Attributes[spanAttrScope] == spanScopeSession {
			roots++
			root = span
		}
	}
	if roots != 1 {
		t.Fatalf("expected exactly one logical session root, got %d", roots)
	}
	runNodes := 0
	for _, span := range spans {
		if span.Kind == spanKindSession && span.Attributes[spanAttrScope] == spanScopeRun {
			runNodes++
			if span.ParentID != root.ID {
				t.Fatalf("run node %s must hang under the logical root", span.ID)
			}
		}
	}
	if runNodes != 2 {
		t.Fatalf("expected two run nodes, got %d", runNodes)
	}
	// 已结束的 run 不得因为会话仍在进行而显示 running。
	for _, span := range spans {
		if span.Attributes[spanAttrRunID] == "run-a" && span.Kind == spanKindSession {
			if span.Status != spanStatusOK {
				t.Fatalf("ended run must not show running, got %s: %+v", span.Status, spans)
			}
		}
	}
}

func TestHarnessPartialRunKeepsIntervals(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	// HMR 中途加载：没有 agent/created，只有工具区间。
	events := []StoredEvent{
		harnessSpanEvent("p1", "tool/call", "run-a", "call-1", base, map[string]any{"tool_name": "bash"}),
		harnessSpanEvent("p2", "tool/result", "run-a", "call-1", base.Add(time.Second), map[string]any{"tool_status": "ok", "tool_name": "bash"}),
	}
	spans := harnessSpans(t, SessionActive, events)
	tools := spansNamed(spans, spanKindTool)
	if len(tools) != 1 || tools[0].Status != spanStatusOK {
		t.Fatalf("a partial run must still pair its tool interval, got %+v", tools)
	}
	var runNode *Span
	for i := range spans {
		if spans[i].Attributes[spanAttrRunID] == "run-a" {
			runNode = &spans[i]
		}
	}
	if runNode == nil || runNode.Attributes["start_observed"] != false {
		t.Fatalf("partial run node must declare start_observed=false, got %+v", runNode)
	}
}

func TestHarnessSourceSeqOrdersSameTimestamp(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	call := harnessSpanEvent("call-evt", "tool/call", "run-a", "call-1", base, map[string]any{
		"tool_name": "bash", "source_seq": 1,
	})
	result := harnessSpanEvent("result-evt", "tool/result", "run-a", "call-1", base, map[string]any{
		"tool_status": "ok", "tool_name": "bash", "source_seq": 2,
	})
	// 上传 sequence 与来源顺序相反：source_seq 必须决定同毫秒内的因果。
	call.Sequence = 20
	result.Sequence = 10
	events := []StoredEvent{
		harnessSpanEvent("start-evt", HarnessAgentCreated, "run-a", "", base.Add(-time.Second), nil),
		call,
		result,
	}
	tools := spansNamed(harnessSpans(t, SessionActive, events), spanKindTool)
	if len(tools) != 1 || tools[0].Status != spanStatusOK {
		t.Fatalf("source_seq must restore causal order, got %+v", tools)
	}
}

func TestHarnessStartIDWithoutResultIDDoesNotFallback(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []StoredEvent{
		harnessSpanEvent("a0", HarnessAgentCreated, "run-a", "", base, nil),
		harnessSpanEvent("a1", "tool/call", "run-a", "call-1", base.Add(time.Second), map[string]any{"tool_name": "bash"}),
		// 结果缺失原生 ID：不得按同名闭合带 ID 的调用。
		harnessSpanEvent("a2", "tool/result", "run-a", "", base.Add(2*time.Second), map[string]any{"tool_status": "error", "tool_name": "bash"}),
	}
	tools := spansNamed(harnessSpans(t, SessionActive, events), spanKindTool)
	if len(tools) != 1 || tools[0].Status != spanStatusRunning {
		t.Fatalf("only ID-less endpoints may pair by name, got %+v", tools)
	}
}

func TestHarnessMixedV1KeepsLegacyIntervals(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	legacy := StoredEvent{
		EventID: "v1-1", AgentProduct: "deepseek-harness",
		NativeEventName: "session/created", ObservedAt: base,
	}
	v2 := harnessSpanEvent("v2-1", HarnessAgentCreated, "run-a", "", base.Add(time.Minute), nil)
	spans := harnessSpans(t, SessionResumed, []StoredEvent{legacy, v2})
	legacyNodes := 0
	for _, span := range spans {
		if span.Attributes[spanAttrScope] == "legacy" {
			legacyNodes++
		}
		if span.Attributes[spanAttrScope] == "legacy" && span.Kind == spanKindSession {
			if span.Attributes["low_confidence"] != true {
				t.Fatal("legacy intervals must be marked low confidence")
			}
		}
	}
	if legacyNodes == 0 {
		t.Fatal("mixed v1+v2 must keep the legacy session interval")
	}
}

func TestHarnessV1AndV2ProfilesDoNotDuplicateIntervals(t *testing.T) {
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	v1Events := []StoredEvent{{
		EventID:         "v1-1",
		AgentProduct:    "deepseek-harness",
		NativeEventName: "session/created",
		ObservedAt:      base,
	}}
	v1Spans := harnessSpans(t, SessionActive, v1Events)
	if len(spansNamed(v1Spans, spanKindSession)) != 1 {
		t.Fatalf("a v1 session must keep one session interval, got %+v", v1Spans)
	}

	v2Events := []StoredEvent{
		harnessSpanEvent("v2-1", "session/created", "run-a", "", base, nil),
		harnessSpanEvent("v2-2", HarnessAgentCreated, "run-a", "", base.Add(time.Second), nil),
	}
	v2Spans := harnessSpans(t, SessionActive, v2Events)
	sessionSpans := spansNamed(v2Spans, spanKindSession)
	if len(sessionSpans) != 2 {
		t.Fatalf("v2 must render one logical root plus one run node, got %d", len(sessionSpans))
	}
	for _, span := range sessionSpans {
		if span.Attributes[spanAttrScope] == spanScopeRun && span.Attributes["event_id"] == "v2-1" {
			t.Fatal("session/created must not open a second run interval")
		}
	}
}
