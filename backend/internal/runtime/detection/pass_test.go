package detection

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// plainStore implements Store only; detection must keep working without the
// optional pass recorder.
type plainStore struct{}

func (s *plainStore) SessionFindings(context.Context, string, string) ([]Finding, error) {
	return nil, nil
}

func (s *plainStore) UpsertFinding(_ context.Context, finding Finding) (Finding, error) {
	return finding, nil
}

func (s *plainStore) SaveSessionGraph(context.Context, string, string, []Fact, Graph) error {
	return nil
}

func (s *plainStore) SaveSemanticState(context.Context, string, string, SemanticState) error {
	return nil
}

// fakePassStore implements Store plus the optional PassRecorder capability.
type fakePassStore struct {
	plainStore
	passes    []PassRecord
	recordErr error
}

func (s *fakePassStore) RecordDetectionPass(_ context.Context, record PassRecord) error {
	s.passes = append(s.passes, record)
	return s.recordErr
}

type failingModel struct{ err error }

func (m failingModel) Generate(context.Context, string, string, string) (ModelResult, error) {
	return ModelResult{}, m.err
}

func newPassEngine(model Model, store Store, config AnalyzerConfig, plan Plan) *Engine {
	return &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return model, nil },
			Config: config,
		},
		Store: store,
		Plan:  plan,
	}
}

func promptEvents() []runtime.StoredEvent {
	return []runtime.StoredEvent{
		storedEvent("e1", "UserPromptSubmit", `{"prompt":"请检查构建日志"}`),
	}
}

func TestEngineRecordsSucceededPass(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)
	engine.WindowReasons = []string{"window_truncated"}

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", promptEvents(), "session_end")
	if err != nil {
		t.Fatalf("检测成功路径不应失败: %v", err)
	}
	if !result.Analyzed {
		t.Fatal("检测结果未标记为已分析")
	}
	if len(store.passes) != 1 {
		t.Fatalf("pass 记录数 = %d，期望 1", len(store.passes))
	}
	pass := store.passes[0]
	if pass.Status != PassStatusSucceeded || pass.ErrorCode != "" {
		t.Fatalf("成功 pass 记录 = %+v", pass)
	}
	if pass.Mode != "full" || pass.OrganizationID != "org" || pass.SessionID != "s1" || pass.EventID != "e1" {
		t.Fatalf("pass 标识不匹配: %+v", pass)
	}
	if pass.ContextOverflow {
		t.Fatal("成功 pass 不应标记 context_overflow")
	}
	if !hasStringValue(pass.TruncationReasons, "window_truncated") {
		t.Fatalf("pass 未记录输入窗口缺口: %v", pass.TruncationReasons)
	}
}

func TestEngineRecordsFailedPass(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := newPassEngine(failingModel{err: errors.New("provider down")}, store, DefaultAnalyzerConfig(), plan)

	_, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", promptEvents(), "session_end")
	if err == nil {
		t.Fatal("模型失败必须返回错误")
	}
	if len(store.passes) != 1 {
		t.Fatalf("pass 记录数 = %d，期望 1", len(store.passes))
	}
	pass := store.passes[0]
	if pass.Status != PassStatusFailed {
		t.Fatalf("失败 pass 状态 = %q", pass.Status)
	}
	if pass.ErrorCode != "model_generate" {
		t.Fatalf("失败 pass 错误码 = %q，期望 model_generate", pass.ErrorCode)
	}
	if pass.ContextOverflow {
		t.Fatal("模型失败不应标记 context_overflow")
	}
}

func TestEngineRecordsBudgetStoppedPassForCurrentEventOverBudget(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	config := DefaultAnalyzerConfig()
	config.MaxInputTokens = 20 // 40 字符预算，单个当前事件也放不下
	engine := newPassEngine(&captureModel{}, store, config, plan)

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", promptEvents(), "session_end")
	if err == nil || !strings.Contains(err.Error(), "analyzer_current_event_over_budget") {
		t.Fatalf("期望当前事件超预算错误，实际 %v", err)
	}
	if result.Coverage.State != CoveragePartial {
		t.Fatalf("超预算结果必须携带 partial 覆盖: %+v", result.Coverage)
	}
	if !hasStringValue(result.Coverage.TruncationReasons, "current_event_over_budget") {
		t.Fatalf("覆盖缺少当前事件超预算原因: %+v", result.Coverage)
	}
	if len(store.passes) != 1 {
		t.Fatalf("pass 记录数 = %d，期望 1", len(store.passes))
	}
	pass := store.passes[0]
	if pass.Status != PassStatusBudgetStopped {
		t.Fatalf("预算终止 pass 状态 = %q", pass.Status)
	}
	if !pass.ContextOverflow {
		t.Fatal("预算终止 pass 必须标记 context_overflow")
	}
	if pass.ErrorCode != "analyzer_current_event_over_budget" {
		t.Fatalf("错误码 = %q", pass.ErrorCode)
	}
	if !hasStringValue(pass.TruncationReasons, "current_event_over_budget") {
		t.Fatalf("pass 截断原因 = %v", pass.TruncationReasons)
	}
}

func TestEngineRecordsSkippedPassByRiskGate(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	plan.RiskGating = true
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)
	events := []runtime.StoredEvent{
		storedEvent("e1", "PreToolUse", `{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`),
	}

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", events, "pre_tool_use")
	if err != nil {
		t.Fatal(err)
	}
	if !result.SkippedByGate {
		t.Fatalf("期望风险门控跳过: %+v", result)
	}
	if len(store.passes) != 1 {
		t.Fatalf("pass 记录数 = %d，期望 1", len(store.passes))
	}
	pass := store.passes[0]
	if pass.Status != PassStatusSkipped || pass.ErrorCode != "risk_gate_skipped" {
		t.Fatalf("门控跳过 pass = %+v", pass)
	}
}

func TestEngineRecordsSkippedPassBySampling(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	plan.SamplingPercent = 1
	eventID := ""
	for i := 0; i < 1000; i++ {
		candidate := fmt.Sprintf("e%d", i)
		if !sampledIn("s1", candidate, plan.SamplingPercent) {
			eventID = candidate
			break
		}
	}
	if eventID == "" {
		t.Skip("找不到未被抽中的事件标识")
	}
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)
	events := []runtime.StoredEvent{
		storedEvent(eventID, "PreToolUse", `{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`),
	}

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", eventID, events, "pre_tool_use")
	if err != nil {
		t.Fatal(err)
	}
	if !result.SkippedBySampling {
		t.Fatalf("期望抽样跳过: %+v", result)
	}
	pass := store.passes[0]
	if pass.Status != PassStatusSkipped || pass.ErrorCode != "sampling_skipped" {
		t.Fatalf("抽样跳过 pass = %+v", pass)
	}
}

func TestEngineRecordsSkippedPassWithoutFacts(t *testing.T) {
	store := &fakePassStore{}
	plan := DefaultPlan()
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)
	events := []runtime.StoredEvent{
		storedEvent("e1", "TotallyUnknownEvent", `{}`),
	}

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", events, "session_end")
	if err != nil {
		t.Fatal(err)
	}
	if result.Analyzed {
		t.Fatal("无事实时不应当标记为已分析")
	}
	if len(store.passes) != 1 {
		t.Fatalf("pass 记录数 = %d，期望 1", len(store.passes))
	}
	pass := store.passes[0]
	if pass.Status != PassStatusSkipped || pass.ErrorCode != "no_facts" {
		t.Fatalf("无事实 pass = %+v", pass)
	}
}

// A pass-recording failure is observability only: detection must still return
// its result.
func TestEnginePassRecordFailureDoesNotFailDetection(t *testing.T) {
	store := &fakePassStore{recordErr: errors.New("db down")}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", promptEvents(), "session_end")
	if err != nil {
		t.Fatalf("pass 记录失败不得影响检测结果: %v", err)
	}
	if !result.Analyzed {
		t.Fatal("检测结果丢失")
	}
}

// A store without PassRecorder must not be treated as one.
func TestEngineWithoutPassRecorderStillAnalyzes(t *testing.T) {
	store := &plainStore{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)

	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "e1", promptEvents(), "session_end")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Analyzed {
		t.Fatal("无 PassRecorder 的存储不应影响检测")
	}
}

func TestPassErrorCodeKeepsLeadingToken(t *testing.T) {
	cases := map[string]string{
		"analyzer_current_event_over_budget": "analyzer_current_event_over_budget",
		"model_generate: provider 502":       "model_generate",
	}
	for input, want := range cases {
		if got := passErrorCode(errors.New(input)); got != want {
			t.Fatalf("passErrorCode(%q) = %q，期望 %q", input, got, want)
		}
	}
	if passErrorCode(nil) != "" {
		t.Fatal("nil 错误应返回空错误码")
	}
	if !IsContextOverflowError(errors.New("analyzer_context_budget_exceeded")) {
		t.Fatal("analyzer_context_budget_exceeded 应识别为 context overflow")
	}
	if IsContextOverflowError(errors.New("model_generate: 502")) {
		t.Fatal("模型错误不应识别为 context overflow")
	}
}
