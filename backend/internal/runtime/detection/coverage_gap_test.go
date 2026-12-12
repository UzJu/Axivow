package detection

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// A gap event that reports real event loss must become a decisive coverage
// gap: the session may be missing evidence, so it can never conclude benign.
func TestLostEventCoverageGapBlocksBenign(t *testing.T) {
	for _, reason := range []string{
		"event_segment_dropped",
		// A truncated hook envelope leaves part of the payload unanalyzed.
		"hook_input_truncated",
		// An unsafe spool is rejected and its events never consumed.
		"event_spool_rejected",
		// Reclaim blocked after a failed spool write risks losing continuity.
		"spool_reclaim_blocked",
	} {
		gap := storedEvent("gap-1", "AxivowCoverageGap", `{"reason":"`+reason+`"}`)
		facts, got := ExtractFact("s1", gap)
		if len(facts) != 0 || got != "coverage_gap:"+reason {
			t.Fatalf("%s facts=%+v reason=%q", reason, facts, got)
		}
	}
	gap := storedEvent("gap-1", "AxivowCoverageGap", `{"reason":"event_segment_dropped"}`)
	facts, reason := ExtractFact("s1", gap)
	if len(facts) != 0 || reason != "coverage_gap:event_segment_dropped" {
		t.Fatalf("facts=%+v reason=%q", facts, reason)
	}

	prompt := storedEvent("e2", "UserPromptSubmit", `{"prompt":"please summarize the build log"}`)
	all, reasons := ExtractFacts("s1", []runtime.StoredEvent{gap, prompt}, 100)
	if len(all) == 0 {
		t.Fatalf("prompt fact missing: %+v", all)
	}
	coverage := SessionCoverage(all, reasons, nil)
	if coverage.State == CoverageComplete {
		t.Fatalf("lost-event window must not look complete: %+v", coverage)
	}
	if !HasDecisiveGap(coverage) {
		t.Fatalf("coverage_gap must be decisive: %+v", coverage)
	}
	finding := Finding{Verdict: VerdictBenign, Status: StatusOpen, Confidence: 0.9, RiskScore: 5}
	ApplyCoverageGate(&finding, coverage)
	if finding.Verdict != VerdictUndetermined {
		t.Fatalf("benign must downgrade over lost events, got %s", finding.Verdict)
	}
}

// Non-loss gap reasons describe endpoint integration state, not missing
// evidence in this session, and keep the historical ignored semantics.
func TestNonLossCoverageGapKeepsSemantics(t *testing.T) {
	for _, reason := range []string{"user_hook_missing", "helper_unavailable", "spool_migrated", "maintenance_cleanup_failed"} {
		event := storedEvent("gap", "AxivowCoverageGap", `{"reason":"`+reason+`"}`)
		facts, got := ExtractFact("s1", event)
		if len(facts) != 0 || got != "" {
			t.Fatalf("%s must stay informational, facts=%+v reason=%q", reason, facts, got)
		}
	}
	prompt := storedEvent("e1", "UserPromptSubmit", `{"prompt":"please summarize the build log"}`)
	all, reasons := ExtractFacts("s1", []runtime.StoredEvent{prompt}, 100)
	coverage := SessionCoverage(all, reasons, nil)
	if coverage.State != CoverageComplete || HasDecisiveGap(coverage) {
		t.Fatalf("a gap-free window must stay complete: %+v", coverage)
	}
}

// spool.skipped / spool.event are native gap receipts without a normalized
// reason field; they still mean the queue recycled real events.
func TestSpoolSkipEventIsCoverageGap(t *testing.T) {
	for _, name := range []string{"spool.skipped", "spool.event"} {
		facts, reason := ExtractFact("s1", storedEvent("skip-1", name, `{}`))
		if len(facts) != 0 || reason != "coverage_gap:"+name {
			t.Fatalf("%s facts=%+v reason=%q", name, facts, reason)
		}
	}
}
