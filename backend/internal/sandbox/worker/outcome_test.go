package worker

import (
	"errors"
	"testing"
)

func TestClassifyOutcomeMarksSnapshotFailureIncomplete(t *testing.T) {
	status, reason := classifyOutcome(true, nil, nil, errors.New("snapshot failed"), nil, nil)
	if status != "failed" || reason != "evidence_collection_incomplete" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
	status, reason = classifyOutcome(true, nil, nil, nil, nil, nil)
	if status != "completed" || reason != "synthetic_scenario_completed_internal_trace_only" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
	if status, _ = classifyOutcome(false, nil, nil, nil, nil, nil); status != "not_exercised" {
		t.Fatalf("unactivated run status=%q", status)
	}
}
