package detection

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Sampling is an asynchronous cost control; the synchronous pass is one
// bounded call and must still run when the hash bucket would not be sampled.
func TestSyncPassIgnoresSampling(t *testing.T) {
	eventID := "e-sync"
	for sampledIn("s1", eventID, 1) {
		eventID += "x"
	}
	event := storedEvent(eventID, "PreToolUse", `{"tool_name":"Read","tool_input":{"file_path":"/tmp/a.txt"}}`)
	events := []runtime.StoredEvent{event}

	model := &captureModel{}
	plan := DefaultPlan()
	plan.RiskGating = false // isolate sampling from the risk gate
	plan.SamplingPercent = 1
	engine := &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return model, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Plan: plan,
	}

	syncResult, err := engine.AnalyzeSessionSync(context.Background(), "org", "s1", eventID, events, "policy_decision")
	if err != nil {
		t.Fatal(err)
	}
	if !syncResult.Analyzed || syncResult.SkippedBySampling {
		t.Fatalf("sync pass must not be sampled: %+v", syncResult)
	}

	asyncResult, err := engine.AnalyzeSession(context.Background(), "org", "s1", eventID, events, "session_event")
	if err != nil {
		t.Fatal(err)
	}
	if !asyncResult.SkippedBySampling || asyncResult.Analyzed {
		t.Fatalf("async pass should still be skippable: %+v", asyncResult)
	}
	if !hasStringValue(asyncResult.Coverage.Missing, "sampling_skipped") {
		t.Fatalf("async skip reason = %+v", asyncResult.Coverage)
	}
}
