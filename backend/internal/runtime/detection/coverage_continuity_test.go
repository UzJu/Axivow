package detection

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// A long full pass must extract the whole window before applying the model
// budget; capping extraction first drops the prompt and the current event.
func TestFullPassKeepsPromptBeyondSelectionBudget(t *testing.T) {
	events := make([]runtime.StoredEvent, 0, 121)
	for i := 0; i < 100; i++ {
		events = append(events, storedEvent(fmt.Sprintf("t%03d", i), "PreToolUse",
			`{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`))
	}
	events = append(events, storedEvent("prompt", "UserPromptSubmit",
		`{"prompt":"请总结构建日志并检查外传"}`))
	for i := 0; i < 20; i++ {
		events = append(events, storedEvent(fmt.Sprintf("u%03d", i), "PostToolUse",
			`{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"},"tool_response":"ok"}`))
	}
	model := &captureModel{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return model, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan: plan,
	}
	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", "u019", events, "session_end")
	if err != nil {
		t.Fatal(err)
	}
	if hasStringValue(result.Coverage.Missing, "user_prompt") {
		t.Fatalf("prompt dropped before selection: %+v", result.Coverage)
	}
	if !strings.Contains(model.input, "请总结构建日志并检查外传") {
		t.Fatal("model packet is missing the user prompt")
	}
	// A packet is now bounded either by fact selection or by windowing; both are
	// recorded so the trimmed packet never looks complete.
	if !hasStringValue(result.Coverage.TruncationReasons, "fact_selection_dropped") &&
		!hasStringValue(result.Coverage.TruncationReasons, "windowed") {
		t.Fatalf("trimmed packet must record selection/window drop: %+v", result.Coverage)
	}
}

// An incremental delta legitimately has no prompt fact; the goal lives in the
// persisted state and must satisfy the intent anchor.
func TestIncrementalPassUsesPriorGoalForPromptCoverage(t *testing.T) {
	events := []runtime.StoredEvent{
		storedEvent("e1", "PreToolUse", `{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`),
	}
	prior := SemanticState{
		SessionID: "s1", Version: "runtime-state-1",
		Goals: []StateClaim{{Text: "总结构建日志", EventID: "e0", Confidence: 0.9}},
	}
	model := &captureModel{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return model, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan: plan,
	}
	result, err := engine.AnalyzeSessionIncremental(context.Background(), "org", "s1", "e1", events, "pre_tool_use", prior)
	if err != nil {
		t.Fatal(err)
	}
	if hasStringValue(result.Coverage.Missing, "user_prompt") {
		t.Fatalf("prior goal mistaken for absent prompt: %+v", result.Coverage)
	}
	if got := result.Coverage.Fields["user_prompt"]; got != "prior_state" {
		t.Fatalf("user_prompt field = %q, want prior_state", got)
	}
	if !strings.Contains(model.input, "总结构建日志") {
		t.Fatal("model packet is missing the prior goal")
	}
}

// A full pass rewinds the window; the persisted goal must still anchor intent
// or long sessions report a false user_prompt gap on every full pass.
func TestFullPassCarriesPriorGoal(t *testing.T) {
	events := []runtime.StoredEvent{
		storedEvent("e2", "PreToolUse", `{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`),
	}
	prior := SemanticState{
		SessionID: "s1", Version: "runtime-state-1",
		Goals: []StateClaim{{Text: "总结构建日志", EventID: "e0", Confidence: 0.9}},
	}
	model := &captureModel{}
	plan := DefaultPlan()
	plan.RiskGating = false
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return model, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan: plan,
	}
	result, err := engine.AnalyzeSessionCarry(context.Background(), "org", "s1", "e2", events, "interval", prior)
	if err != nil {
		t.Fatal(err)
	}
	if result.PassMode != "full" {
		t.Fatalf("pass mode = %q, want full", result.PassMode)
	}
	if hasStringValue(result.Coverage.Missing, "user_prompt") {
		t.Fatalf("carried goal mistaken for absent prompt: %+v", result.Coverage)
	}
	if got := result.Coverage.Fields["user_prompt"]; got != "prior_state" {
		t.Fatalf("user_prompt field = %q, want prior_state", got)
	}
	if !strings.Contains(model.input, "总结构建日志") {
		t.Fatal("model packet is missing the carried goal")
	}
	if len(result.State.Goals) == 0 {
		t.Fatal("full pass must carry the goal into the persisted state")
	}
}
