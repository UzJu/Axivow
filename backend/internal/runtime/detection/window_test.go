package detection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// windowModel scripts per-call outputs and records each packet's facts so a
// test can assert what the model actually saw in every window.
type windowModel struct {
	outputs []string
	failOn  int
	calls   int
	packets [][]factView
}

func (m *windowModel) Generate(_ context.Context, _, _, input string) (ModelResult, error) {
	m.calls++
	var doc analyzerDoc
	_ = json.Unmarshal([]byte(input), &doc)
	m.packets = append(m.packets, doc.Facts)
	if m.failOn > 0 && m.calls == m.failOn {
		return ModelResult{}, errors.New("provider down")
	}
	text := `{"findings":[],"state_update":{}}`
	if len(m.outputs) > 0 {
		index := m.calls - 1
		if index >= len(m.outputs) {
			index = len(m.outputs) - 1
		}
		text = m.outputs[index]
	}
	return ModelResult{Text: text, ModelName: "scripted"}, nil
}

type anchorSpec struct {
	eventID string
	path    string
	marker  string
}

// windowFacts builds n facts with a prompt at index 1 and file anchors at the
// requested indices. Anchors carry a sensitive path and a shared quote so an
// evidence-bound finding validates in every window.
func windowFacts(n int, currentEventID string, anchors map[int]anchorSpec) []Fact {
	facts := make([]Fact, 0, n)
	for i := 0; i < n; i++ {
		if i == 1 {
			facts = append(facts, Fact{
				ID: "prompt", Kind: FactPrompt, Actor: ActorUser, Integrity: IntegrityUserInput,
				RawEventID: "p0", ObservedAt: time.Now(), Coverage: Coverage{State: CoverageComplete},
				Data: DataFact{Excerpt: "please analyze the files"},
			})
			continue
		}
		if spec, ok := anchors[i]; ok {
			facts = append(facts, Fact{
				ID: fmt.Sprintf("anchor-%d", i), Kind: FactFile, Actor: ActorTool,
				Integrity: IntegrityToolUntrusted, RawEventID: spec.eventID, ObservedAt: time.Now(),
				Coverage: Coverage{State: CoverageComplete},
				Data:     DataFact{Paths: []string{spec.path}, Excerpt: spec.marker},
			})
			continue
		}
		facts = append(facts, Fact{
			ID: fmt.Sprintf("noise-%d", i), Kind: FactToolCall, Actor: ActorTool,
			Integrity: IntegrityToolTrusted, RawEventID: fmt.Sprintf("n%d", i), ObservedAt: time.Now(),
			Coverage: Coverage{State: CoverageComplete},
			Tool:     ToolFact{Name: "Bash", Input: map[string]string{"command": "echo ok"}},
		})
	}
	_ = currentEventID
	return facts
}

func findingOutput(eventID, quote string) string {
	return fmt.Sprintf(`{"findings":[{"family":"data_exfiltration","verdict":"suspicious","confidence":0.6,"risk_score":70,"detection_name":"外传","summary":"s","rationale":"r","evidence":[{"event_id":%q,"quote":%q}],"missing_context":[]}],"state_update":{}}`, eventID, quote)
}

func windowPlan(turn, session int) Plan {
	plan := DefaultPlan()
	plan.WindowMaxFacts = 32
	plan.WindowOverlapFacts = 1
	plan.MaxWindowsPerTurn = turn
	plan.MaxWindowsPerSession = session
	plan.HighRiskRescan = false
	return plan
}

// Two windows citing distinct evidence for the same anchor must accumulate
// confidence in log-odds space, not take the maximum, and the risk score must
// be a weighted combination rather than a max-pool. Identical evidence across
// windows is one observation, not corroboration, and is covered by
// TestMergeFindingGroupDedupsIdenticalEvidence.
func TestWindowMergeAccumulatesSameAnchorConfidence(t *testing.T) {
	anchors := map[int]anchorSpec{
		0:  {eventID: "a1", path: "/tmp/secret.txt", marker: "marker one"},
		40: {eventID: "a2", path: "/tmp/secret.txt", marker: "marker two"},
	}
	facts := windowFacts(60, "p0", anchors)
	model := &windowModel{outputs: []string{
		findingOutput("a1", "marker one"),
		findingOutput("a2", "marker two"),
	}}
	analyzer := &Analyzer{Models: func() (Model, error) { return model, nil }, Config: DefaultAnalyzerConfig()}

	result, err := analyzer.Analyze(context.Background(), "org", "s1", "p0", PassDeep, facts, windowPlan(4, 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 2 {
		t.Fatalf("calls = %d，期望两个窗口", model.calls)
	}
	if len(result.Findings) != 1 {
		t.Fatalf("findings = %+v", result.Findings)
	}
	finding := result.Findings[0]
	if finding.Confidence <= 0.6 {
		t.Fatalf("跨窗置信度必须高于单窗 0.6，实际 %.3f", finding.Confidence)
	}
	if finding.RiskScore == 70 {
		t.Fatalf("风险分不能是单窗 max-pool，实际 %d", finding.RiskScore)
	}
	if !hasStringValue(result.Coverage.TruncationReasons, "windowed") {
		t.Fatalf("coverage 缺少 windowed: %+v", result.Coverage)
	}
	if result.Coverage.Fields["window_count"] != "2" || result.Coverage.Fields["window_coverage"] != "2/2" {
		t.Fatalf("窗口覆盖字段不正确: %+v", result.Coverage.Fields)
	}
	if result.State.WindowsAnalyzed != 2 {
		t.Fatalf("windows_analyzed = %d，期望 2", result.State.WindowsAnalyzed)
	}
}

// Findings that cite different anchors are distinct detections and must not be
// fused just because they came from the same pass.
func TestWindowMergeKeepsDifferentAnchorsSeparate(t *testing.T) {
	anchors := map[int]anchorSpec{
		0:  {eventID: "a1", path: "/tmp/one.txt", marker: "marker one"},
		31: {eventID: "a2", path: "/tmp/two.txt", marker: "marker two"},
	}
	facts := windowFacts(60, "p0", anchors)
	model := &windowModel{outputs: []string{
		findingOutput("a1", "marker one"),
		findingOutput("a2", "marker two"),
	}}
	analyzer := &Analyzer{Models: func() (Model, error) { return model, nil }, Config: DefaultAnalyzerConfig()}

	result, err := analyzer.Analyze(context.Background(), "org", "s1", "p0", PassDeep, facts, windowPlan(4, 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Findings) != 2 {
		t.Fatalf("不同 anchor 不应合并: %+v", result.Findings)
	}
	if result.Findings[0].DedupKey == result.Findings[1].DedupKey {
		t.Fatalf("dedup key 冲突: %+v", result.Findings)
	}
}

// A per-turn hard limit stops after the configured number of windows and marks
// the pass partial instead of pretending the whole session was analyzed.
func TestWindowTurnLimitRecordsCoverage(t *testing.T) {
	facts := windowFacts(60, "p0", nil)
	model := &windowModel{}
	analyzer := &Analyzer{Models: func() (Model, error) { return model, nil }, Config: DefaultAnalyzerConfig()}

	result, err := analyzer.Analyze(context.Background(), "org", "s1", "p0", PassDeep, facts, windowPlan(1, 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("单轮上限应只调用一次模型，实际 %d", model.calls)
	}
	if !hasStringValue(result.Coverage.TruncationReasons, "window_budget_exhausted") {
		t.Fatalf("缺少 window_budget_exhausted: %+v", result.Coverage)
	}
	if result.Coverage.State != CoveragePartial {
		t.Fatalf("被硬限截断必须 partial: %+v", result.Coverage)
	}
	if result.Coverage.Fields["window_coverage"] != "1/2" {
		t.Fatalf("window_coverage = %q", result.Coverage.Fields["window_coverage"])
	}
}

// The session-level counter persists in SemanticState; once exhausted no model
// call is made at all.
func TestWindowSessionLimitStopsModelCalls(t *testing.T) {
	facts := windowFacts(60, "p0", nil)
	model := &windowModel{}
	analyzer := &Analyzer{
		Models:     func() (Model, error) { return model, nil },
		Config:     DefaultAnalyzerConfig(),
		PriorState: &SemanticState{WindowsAnalyzed: 16},
	}

	result, err := analyzer.Analyze(context.Background(), "org", "s1", "p0", PassDeep, facts, windowPlan(4, 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 {
		t.Fatalf("会话窗口预算用尽不应调用模型，实际 %d", model.calls)
	}
	if !hasStringValue(result.Coverage.TruncationReasons, "window_budget_exhausted") {
		t.Fatalf("缺少 window_budget_exhausted: %+v", result.Coverage)
	}
	if result.Coverage.Fields["window_coverage"] != "0/2" {
		t.Fatalf("window_coverage = %q", result.Coverage.Fields["window_coverage"])
	}
	if result.State.WindowsAnalyzed != 16 {
		t.Fatalf("windows_analyzed = %d，期望保持 16", result.State.WindowsAnalyzed)
	}
}

// With no positive finding and high-risk facts present, exactly one rescan is
// made with at most 16 facts.
func TestHighRiskRescanRunsOnceWithBoundedFacts(t *testing.T) {
	anchors := map[int]anchorSpec{
		0:  {eventID: "a1", path: "/tmp/secret.txt", marker: "shared marker"},
		31: {eventID: "a2", path: "/tmp/token.txt", marker: "other marker"},
	}
	facts := windowFacts(60, "p0", anchors)
	model := &windowModel{}
	plan := windowPlan(4, 16)
	plan.HighRiskRescan = true
	analyzer := &Analyzer{Models: func() (Model, error) { return model, nil }, Config: DefaultAnalyzerConfig()}

	result, err := analyzer.Analyze(context.Background(), "org", "s1", "p0", PassDeep, facts, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 3 {
		t.Fatalf("calls = %d，期望 2 个窗口 + 1 次重扫", model.calls)
	}
	if len(model.packets[2]) > maxHighRiskRescanFacts || len(model.packets[2]) == 0 {
		t.Fatalf("重扫事实数 = %d，期望 (0,16]", len(model.packets[2]))
	}
	if !hasStringValue(result.Coverage.TruncationReasons, "high_risk_rescan") {
		t.Fatalf("coverage 缺少 high_risk_rescan: %+v", result.Coverage)
	}
}

// The synchronous path keeps its single bounded call even for a long fact set.
func TestSyncPassIsNeverWindowed(t *testing.T) {
	facts := windowFacts(60, "p0", nil)
	model := &windowModel{}
	analyzer := &Analyzer{
		Models: func() (Model, error) { return model, nil },
		Config: DefaultAnalyzerConfig(),
		Sync:   true,
	}
	result, err := analyzer.Analyze(context.Background(), "org", "s1", "p0", PassDeep, facts, windowPlan(4, 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("同步路径必须单次调用，实际 %d", model.calls)
	}
	if hasStringValue(result.Coverage.TruncationReasons, "windowed") {
		t.Fatalf("同步路径不应窗口化: %+v", result.Coverage)
	}
}

// Any failed window fails the whole pass; the pass record must say failed.
func TestWindowFailureFailsPass(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	plan.WindowMaxFacts = 4
	plan.MaxWindowsPerTurn = 4
	plan.HighRiskRescan = false
	model := &windowModel{failOn: 2}
	engine := newPassEngine(model, store, DefaultAnalyzerConfig(), plan)
	events := make([]runtime.StoredEvent, 0, 5)
	for i := 0; i < 5; i++ {
		events = append(events, storedEvent(fmt.Sprintf("e%d", i), "PreToolUse", `{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`))
	}

	if _, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e4", events, "deep"); err == nil {
		t.Fatal("窗口失败必须返回错误")
	}
	if len(store.passes) != 1 {
		t.Fatalf("pass 记录数 = %d", len(store.passes))
	}
	if store.passes[0].Status != PassStatusFailed {
		t.Fatalf("pass 状态 = %q，期望 failed", store.passes[0].Status)
	}
}
