package judgment

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// Sampling and the risk gate are distinct cost controls; a sync judgment must
// report which one skipped the pass.
func TestSkippedJudgmentErrorCode(t *testing.T) {
	cases := []struct {
		name   string
		result detection.SessionResult
		want   string
	}{
		{"sampling", detection.SessionResult{SkippedBySampling: true}, "sampling_skipped"},
		{"gate", detection.SessionResult{SkippedByGate: true}, "risk_gate_skipped"},
		{"not analyzed", detection.SessionResult{}, "risk_gate_skipped"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := skippedJudgmentErrorCode(tc.result); got != tc.want {
				t.Fatalf("error code = %q, want %q", got, tc.want)
			}
		})
	}
}
