package detection

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestSemanticStateModelViewStripsBookkeeping(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	state := SemanticState{
		SessionID: "s1", Version: "v1",
		Goals:                []StateClaim{{Text: "整理配置", EventID: "e1"}},
		LastJudgedObservedAt: now,
		LastJudgedSequence:   42,
		LastJudgedEventID:    "evt-42",
		LastFullPassAt:       now,
		EventsSinceFullPass:  7,
	}
	view := state.ModelView()
	if !view.LastJudgedObservedAt.IsZero() || view.LastJudgedSequence != 0 ||
		view.LastJudgedEventID != "" || !view.LastFullPassAt.IsZero() || view.EventsSinceFullPass != 0 {
		t.Fatalf("ModelView 泄漏了簿记字段: %+v", view)
	}
	if len(view.Goals) != 1 || view.Goals[0].Text != "整理配置" {
		t.Fatalf("ModelView 丢失了语义内容: %+v", view)
	}
}

func TestPlanFullPassDue(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	plan := DefaultPlan()
	prior := &SemanticState{LastFullPassAt: now.Add(-time.Minute)}
	if !plan.FullPassDue("session_end", prior, 1, now) {
		t.Fatal("session_end 必须触发全量复核")
	}
	if plan.FullPassDue("session_event", prior, 1, now) {
		t.Fatal("正常增量事件不应触发全量复核")
	}
	if !plan.FullPassDue("session_event", nil, 1, now) {
		t.Fatal("无历史状态时必须全量")
	}
	if !plan.FullPassDue("session_event", prior, fullPassIntervalEvents, now) {
		t.Fatal("事件数达到阈值必须全量")
	}
	stale := &SemanticState{LastFullPassAt: now.Add(-time.Duration(fullPassIntervalSeconds) * time.Second)}
	if !plan.FullPassDue("session_event", stale, 1, now) {
		t.Fatal("时间达到阈值必须全量")
	}
	if !plan.FullPassDue("session_event", &SemanticState{}, 1, now) {
		t.Fatal("从未全量过必须全量")
	}
}

type incrementalCaptureModel struct {
	system string
	input  string
}

func (m *incrementalCaptureModel) Generate(_ context.Context, _, system, input string) (ModelResult, error) {
	m.system, m.input = system, input
	return ModelResult{Text: `{"findings":[],"state_update":{}}`, ModelName: "capture"}, nil
}

func TestIncrementalPassStartsFromPriorState(t *testing.T) {
	capture := &incrementalCaptureModel{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return capture, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan: plan,
		Now:  func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) },
	}
	prior := SemanticState{
		SessionID: "s1", Version: "state-1",
		Goals:               []StateClaim{{Text: "汇总配置项", EventID: "e1"}},
		LastJudgedSequence:  5,
		LastFullPassAt:      time.Date(2026, 12, 7, 9, 59, 0, 0, time.UTC),
		EventsSinceFullPass: 3,
	}
	events := []runtime.StoredEvent{
		storedEvent("e6", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo 6"}}`),
		storedEvent("e7", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo 7"}}`),
	}
	events[0].Sequence, events[1].Sequence = 6, 7

	result, err := engine.AnalyzeSessionIncremental(context.Background(), "org-1", "s1", "e7", events, "session_event", prior)
	if err != nil {
		t.Fatalf("AnalyzeSessionIncremental: %v", err)
	}
	if result.PassMode != "incremental" || result.DeltaEvents != 2 || !result.PriorStateUsed {
		t.Fatalf("pass_mode=%q delta=%d prior=%v", result.PassMode, result.DeltaEvents, result.PriorStateUsed)
	}
	if result.State.LastJudgedSequence != 7 {
		t.Fatalf("cursor = %d，期望 7", result.State.LastJudgedSequence)
	}
	if result.State.EventsSinceFullPass != 5 {
		t.Fatalf("events_since_full_pass = %d，期望 5（3+2）", result.State.EventsSinceFullPass)
	}
	var doc analyzerDoc
	if err := json.Unmarshal([]byte(capture.input), &doc); err != nil {
		t.Fatalf("解析模型输入: %v", err)
	}
	if doc.PassMode != "incremental" {
		t.Fatalf("模型输入缺少 pass_mode: %+v", doc)
	}
	if doc.State.LastJudgedSequence != 0 {
		t.Fatal("state 不应携带簿记字段")
	}
	if len(doc.State.Goals) == 0 || doc.State.Goals[0].Text != "汇总配置项" {
		t.Fatalf("state 丢失了上一轮目标: %+v", doc.State)
	}
}

type incrementalGraphStore struct {
	graphSaves int
	stateSaves int
	prior      SemanticState
	savedState SemanticState
}

func (s *incrementalGraphStore) SaveSessionGraph(context.Context, string, string, []Fact, Graph) error {
	s.graphSaves++
	return nil
}

func (s *incrementalGraphStore) SessionDetectionState(context.Context, string, string) (SemanticState, error) {
	return s.prior, nil
}

func (s *incrementalGraphStore) SaveSemanticState(_ context.Context, _ string, _ string, state SemanticState) error {
	s.stateSaves++
	s.savedState = state
	return nil
}

func (s *incrementalGraphStore) SessionFindings(context.Context, string, string) ([]Finding, error) {
	return nil, nil
}

func (s *incrementalGraphStore) UpsertFinding(_ context.Context, finding Finding) (Finding, error) {
	return finding, nil
}

func TestIncrementalPassDoesNotOverwriteSessionGraph(t *testing.T) {
	capture := &incrementalCaptureModel{}
	store := &incrementalGraphStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return capture, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan:  plan,
		Store: store,
		Now:   func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) },
	}
	prior := SemanticState{SessionID: "s1", Version: "state-1", LastJudgedSequence: 5}
	events := []runtime.StoredEvent{
		storedEvent("e6", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo 6"}}`),
	}
	events[0].Sequence = 6

	if _, err := engine.AnalyzeSessionIncremental(context.Background(), "org-1", "s1", "e6", events, "session_event", prior); err != nil {
		t.Fatalf("AnalyzeSessionIncremental: %v", err)
	}
	if store.graphSaves != 0 {
		t.Fatalf("增量 pass 不得覆盖会话图，实际写入 %d 次", store.graphSaves)
	}
	if store.stateSaves != 1 {
		t.Fatalf("增量 pass 必须持久化语义状态，实际 %d 次", store.stateSaves)
	}

	full := []runtime.StoredEvent{
		storedEvent("e1", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo 1"}}`),
		storedEvent("e2", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo 2"}}`),
	}
	full[0].Sequence, full[1].Sequence = 1, 2
	if _, err := engine.AnalyzeSession(context.Background(), "org-1", "s2", "e2", full, "session_event"); err != nil {
		t.Fatalf("AnalyzeSession: %v", err)
	}
	if store.graphSaves != 1 {
		t.Fatalf("全量 pass 必须写入会话图，实际 %d 次", store.graphSaves)
	}
}

// 同步 pass 更新 goals/constraints，但必须保留异步拥有的增量游标。
func TestSyncPassPreservesAsyncBookkeeping(t *testing.T) {
	capture := &incrementalCaptureModel{}
	fullPassAt := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	store := &incrementalGraphStore{prior: SemanticState{
		SessionID: "s1", Version: "state-1", LastJudgedSequence: 4,
		LastJudgedEventID: "e4", LastFullPassAt: fullPassAt, EventsSinceFullPass: 2,
	}}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return capture, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan:  plan,
		Store: store,
		Now:   func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) },
	}
	events := []runtime.StoredEvent{
		storedEvent("e5", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo 5"}}`),
	}
	events[0].Sequence = 5
	if _, err := engine.AnalyzeSessionSync(context.Background(), "org-1", "s1", "e5", events, "policy_decision"); err != nil {
		t.Fatalf("AnalyzeSessionSync: %v", err)
	}
	if store.stateSaves != 1 {
		t.Fatalf("同步 pass 必须持久化状态，实际 %d 次", store.stateSaves)
	}
	got := store.savedState
	if got.LastJudgedSequence != 4 || got.EventsSinceFullPass != 2 || !got.LastFullPassAt.Equal(fullPassAt) {
		t.Fatalf("同步 pass 必须保留异步簿记: %+v", got)
	}
}

func TestIncrementalAnalyzerSendsDeltaContract(t *testing.T) {
	capture := &incrementalCaptureModel{}
	prior := SemanticState{Goals: []StateClaim{{Text: "整理配置", EventID: "e1"}}}
	analyzer := &Analyzer{
		Models:      func() (Model, error) { return capture, nil },
		Config:      DefaultAnalyzerConfig(),
		Incremental: true,
		PriorState:  &prior,
	}
	events := []runtime.StoredEvent{
		storedEvent("e2", "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"echo hi"}}`),
	}
	plan := DefaultPlan()
	facts, _ := ExtractFacts("s1", events, plan.MaxFactsFor(PassFast))
	if _, err := analyzer.Analyze(context.Background(), "org-1", "s1", "e2", PassFast, facts, plan, nil); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !strings.Contains(capture.system, "incremental pass") {
		t.Fatalf("增量提示词必须说明增量语义: %q", capture.system)
	}
	var doc analyzerDoc
	if err := json.Unmarshal([]byte(capture.input), &doc); err != nil {
		t.Fatalf("解析模型输入: %v", err)
	}
	if doc.PassMode != "incremental" || len(doc.State.Goals) == 0 || doc.State.Goals[0].Text != "整理配置" {
		t.Fatalf("模型输入不正确: %+v", doc)
	}
}
