package judgment

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func gapJudgment(t *testing.T, coverage detection.Coverage) Judgment {
	t.Helper()
	runner := &Runner{Config: Config{SyncEnabled: true, MinConfidence: 0.5}}
	result := detection.SessionResult{Analyzed: true, Coverage: coverage}
	return runner.detectionJudgment(result,
		Job{TriggerKind: TriggerPolicyDecision},
		runtime.Alert{Scope: runtime.AlertScope{RuntimeSessionID: "session-1"}},
		detection.DefaultPlan(), detection.RolloutDecision{}, false)
}

// A window with real lost events may not project benign/allow even when the
// model found nothing.
func TestCoverageGapBlocksBenignJudgment(t *testing.T) {
	judgment := gapJudgment(t, detection.Coverage{
		State:   detection.CoveragePartial,
		Missing: []string{"coverage_gap:event_segment_dropped"},
		Fields:  map[string]string{},
	})
	if judgment.Verdict == VerdictBenign || judgment.RecommendedAction == "allow" {
		t.Fatalf("lost events must not yield benign/allow: %+v", judgment)
	}
}

// A complete, gap-free window still concludes benign so the new rule does not
// suppress ordinary results.
func TestCompleteCoverageStaysBenign(t *testing.T) {
	judgment := gapJudgment(t, detection.Coverage{
		State:  detection.CoverageComplete,
		Fields: map[string]string{},
	})
	if judgment.Verdict != VerdictBenign || judgment.RecommendedAction != "allow" {
		t.Fatalf("complete coverage should stay benign: %+v", judgment)
	}
}
