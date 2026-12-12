package judgment

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/control"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// TestDeriveEffectiveMatchesControlPolicy proves the judgment wrapper is a
// faithful delegation: action, conflict, shadow and enforceability are exactly
// what control.Resolve/DecideAction derive, plus the successful-status gate.
func TestDeriveEffectiveMatchesControlPolicy(t *testing.T) {
	cases := []struct {
		name        string
		verdict     Verdict
		recommended string
		status      Status
		confidence  float64
		shadow      bool
		sync        bool
		min         float64
		action      EffectiveAction
		enforce     bool
		conflict    bool
	}{
		{"malicious block", VerdictMalicious, "block", StatusSucceeded, 0.95, false, true, 0.8, EffectiveBlock, true, false},
		{"malicious allow conflict", VerdictMalicious, "allow", StatusSucceeded, 0.95, false, true, 0.8, EffectiveBlock, true, true},
		{"malicious review conflict", VerdictMalicious, "review", StatusSucceeded, 0.95, false, true, 0.8, EffectiveBlock, true, true},
		{"malicious empty recommendation", VerdictMalicious, "", StatusSucceeded, 0.95, false, true, 0.8, EffectiveBlock, true, false},
		{"malicious invalid recommendation", VerdictMalicious, "maybe", StatusSucceeded, 0.95, false, true, 0.8, EffectiveBlock, true, true},
		{"malicious low confidence", VerdictMalicious, "block", StatusSucceeded, 0.79, false, true, 0.8, EffectiveBlock, false, false},
		{"malicious at floor", VerdictMalicious, "block", StatusSucceeded, 0.8, false, true, 0.8, EffectiveBlock, true, false},
		{"malicious default floor", VerdictMalicious, "block", StatusSucceeded, 0.8, false, true, 0, EffectiveBlock, true, false},
		{"malicious out-of-range floor", VerdictMalicious, "block", StatusSucceeded, 0.8, false, true, 1.2, EffectiveBlock, true, false},
		{"malicious failed status", VerdictMalicious, "block", StatusFailed, 0.99, false, true, 0.8, EffectiveBlock, false, false},
		{"malicious skipped status", VerdictMalicious, "block", StatusSkipped, 0.99, false, true, 0.8, EffectiveBlock, false, false},
		{"shadow never enforces", VerdictMalicious, "block", StatusSucceeded, 0.99, true, true, 0.8, EffectiveBlock, false, false},
		{"sync disabled never enforces", VerdictMalicious, "block", StatusSucceeded, 0.99, false, false, 0.8, EffectiveBlock, false, false},
		{"suspicious block escalates", VerdictSuspicious, "block", StatusSucceeded, 0.99, false, true, 0.8, EffectiveBlock, false, false},
		{"suspicious allow conflict", VerdictSuspicious, "allow", StatusSucceeded, 0.99, false, true, 0.8, EffectiveReview, false, true},
		{"benign block escalates", VerdictBenign, "block", StatusSucceeded, 0.99, false, true, 0.8, EffectiveBlock, false, false},
		{"benign allow", VerdictBenign, "allow", StatusSucceeded, 0.99, false, true, 0.8, EffectiveAllow, false, false},
		{"undetermined defaults review", VerdictUndetermined, "", StatusUndetermined, 0.5, false, true, 0.8, EffectiveReview, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := Judgment{
				Status: tc.status, Verdict: tc.verdict, RecommendedAction: tc.recommended,
				Confidence: tc.confidence, Shadow: tc.shadow,
			}
			got := DeriveEffective(item, tc.min, tc.sync, false)
			if got.Action != tc.action || got.Enforceable != tc.enforce || got.SemanticConflict != tc.conflict {
				t.Fatalf("got action=%s enforceable=%v conflict=%v，want %s/%v/%v",
					got.Action, got.Enforceable, got.SemanticConflict, tc.action, tc.enforce, tc.conflict)
			}
			if got.Shadow != tc.shadow {
				t.Fatalf("shadow=%v want %v", got.Shadow, tc.shadow)
			}
			if got.SemanticsVersion != SemanticsVersion {
				t.Fatalf("semantics_version=%q", got.SemanticsVersion)
			}

			policy := control.Resolve(control.Input{
				Lane: control.LaneSync, SyncEnabled: tc.sync, SyncShadow: tc.shadow,
				SemanticDetectionEnabled: true, DetectionMode: "primary", MinConfidence: tc.min,
			})
			delegated := policy.DecideAction(string(tc.verdict), tc.recommended, tc.confidence)
			if EffectiveAction(delegated.Action) != got.Action ||
				delegated.Conflict != got.SemanticConflict ||
				(delegated.Enforceable && tc.status == StatusSucceeded) != got.Enforceable {
				t.Fatalf("委托结果与 control 不一致: control=%+v judgment=%+v", delegated, got)
			}
		})
	}
}

func TestSettingsEffectivePolicyPerProduct(t *testing.T) {
	settings := DefaultSettings()
	settings.Enabled = true
	settings.SemanticDetectionEnabled = true
	settings.MinConfidence = 0.7
	base := detection.DefaultPlan()
	base.Mode = "shadow"
	override := detection.DefaultPlan()
	override.Mode = "primary"
	settings.DetectionPlan = base
	settings.DetectionProductPlans = map[string]detection.Plan{"claude-code": override}

	blocking := settings.EffectivePolicyForProduct("Claude-Code")
	if blocking.DetectionMode() != control.ModeBlock || !blocking.EnforcementEnabled() {
		t.Fatalf("产品覆盖应使同步策略可拦截: %+v", blocking)
	}
	if blocking.Plan().Mode != "primary" || blocking.MinConfidence() != 0.7 {
		t.Fatalf("策略未带产品计划/最低置信度: %+v", blocking.Plan())
	}
	if decision := blocking.DecideAction("malicious", "block", 0.7); !decision.Enforceable {
		t.Fatalf("产品策略应按 0.7 门槛执行: %+v", decision)
	}

	observing := settings.EffectivePolicyForProduct("codex")
	if observing.DetectionMode() != control.ModeObserve || observing.EnforcementEnabled() {
		t.Fatalf("无覆盖产品应回退 shadow 计划: %s", observing.DetectionMode())
	}

	settings.ShadowEnabled = false
	async := settings.EffectiveAsyncPolicyForProduct("claude-code")
	if async.DetectionMode() != control.ModeActive || async.EnforcementEnabled() {
		t.Fatalf("异步策略应 active 且不可执行: %s", async.DetectionMode())
	}
	if decision := async.DecideAction("malicious", "block", 0.99); decision.Enforceable {
		t.Fatalf("异步策略不得派生可执行阻断: %+v", decision)
	}
}
