package judgment

import (
	"strings"
	"testing"
)

// failure_mode=closed denies at a verified synchronous control point when the
// sync judgment failed; every other combination keeps the derived result.
func TestApplyFailureClosed(t *testing.T) {
	cases := []struct {
		name     string
		config   Config
		item     Judgment
		wantDeny bool
	}{
		{"closed denies failed", Config{FailureMode: "closed", SyncEnabled: true},
			Judgment{Status: StatusFailed, Verdict: VerdictUndetermined, EffectiveAction: "review"}, true},
		{"observe allows", Config{FailureMode: "observe", SyncEnabled: true},
			Judgment{Status: StatusFailed, Verdict: VerdictUndetermined, EffectiveAction: "review"}, false},
		{"closed without sync allows", Config{FailureMode: "closed", SyncEnabled: false},
			Judgment{Status: StatusFailed, Verdict: VerdictUndetermined, EffectiveAction: "review"}, false},
		{"shadow allows", Config{FailureMode: "closed", SyncEnabled: true},
			Judgment{Status: StatusFailed, Verdict: VerdictUndetermined, EffectiveAction: "review", Shadow: true}, false},
		{"gating skip is not a failure", Config{FailureMode: "closed", SyncEnabled: true},
			Judgment{Status: StatusSkipped, Verdict: VerdictUndetermined, EffectiveAction: "allow"}, false},
		{"undetermined verdict is not a failure", Config{FailureMode: "closed", SyncEnabled: true},
			Judgment{Status: StatusUndetermined, Verdict: VerdictUndetermined, EffectiveAction: "review"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := tc.item
			ApplyFailureClosed(&item, tc.config)
			if tc.wantDeny {
				if item.EffectiveAction != string(EffectiveBlock) || !item.Enforceable {
					t.Fatalf("closed 必须拒绝: %+v", item)
				}
				if !strings.Contains(item.Rationale, "失败关闭") {
					t.Fatalf("rationale 未说明失败关闭: %q", item.Rationale)
				}
				return
			}
			if item.EffectiveAction == string(EffectiveBlock) && item.Enforceable {
				t.Fatalf("不得拒绝: %+v", item)
			}
		})
	}
}
