package control

import (
	"reflect"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func primaryPlan() detection.Plan {
	plan := detection.DefaultPlan()
	plan.Mode = "primary"
	return plan
}

func shadowPlan() detection.Plan {
	plan := detection.DefaultPlan()
	plan.Mode = "shadow"
	return plan
}

func TestResolveSyncModes(t *testing.T) {
	blocking := Input{
		Lane: LaneSync, SyncEnabled: true, SemanticDetectionEnabled: true,
		DetectionPlan: primaryPlan(), MinConfidence: 0.8,
	}
	cases := []struct {
		name        string
		mutate      func(*Input)
		mode        string
		enforcement bool
		reason      string
	}{
		{name: "block", mutate: func(*Input) {}, mode: ModeBlock, enforcement: true},
		{name: "sync disabled", mutate: func(in *Input) { in.SyncEnabled = false }, mode: ModeOff, reason: "sync_disabled"},
		{name: "sync shadow", mutate: func(in *Input) { in.SyncShadow = true }, mode: ModeObserve, reason: "sync_shadow"},
		{name: "semantic disabled", mutate: func(in *Input) { in.SemanticDetectionEnabled = false }, mode: ModeObserve, reason: "semantic_detection_disabled"},
		{name: "plan shadow", mutate: func(in *Input) { in.DetectionPlan = shadowPlan() }, mode: ModeObserve, reason: "detection_plan_shadow"},
		{name: "explicit mode override", mutate: func(in *Input) { in.DetectionMode = "primary"; in.DetectionPlan = shadowPlan() }, mode: ModeBlock, enforcement: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := blocking
			tc.mutate(&in)
			policy := Resolve(in)
			if policy.DetectionMode() != tc.mode {
				t.Fatalf("mode=%q want %q", policy.DetectionMode(), tc.mode)
			}
			if policy.EnforcementEnabled() != tc.enforcement {
				t.Fatalf("enforcement=%v want %v", policy.EnforcementEnabled(), tc.enforcement)
			}
			if tc.reason != "" && !contains(policy.Reasons(), tc.reason) {
				t.Fatalf("reasons=%v 缺少 %q", policy.Reasons(), tc.reason)
			}
		})
	}
}

func TestResolveAsyncNeverEnforces(t *testing.T) {
	cases := []struct {
		name   string
		input  Input
		mode   string
		reason string
	}{
		{"disabled", Input{Lane: LaneAsync, DetectionPlan: primaryPlan()}, ModeOff, "async_disabled"},
		{"shadow switch", Input{Lane: LaneAsync, AsyncEnabled: true, AsyncShadow: true, DetectionPlan: primaryPlan()}, ModeShadow, "async_shadow"},
		{"plan shadow", Input{Lane: LaneAsync, AsyncEnabled: true, DetectionPlan: shadowPlan()}, ModeShadow, "detection_plan_shadow"},
		{"active", Input{Lane: LaneAsync, AsyncEnabled: true, DetectionPlan: primaryPlan()}, ModeActive, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := Resolve(tc.input)
			if policy.DetectionMode() != tc.mode {
				t.Fatalf("mode=%q want %q", policy.DetectionMode(), tc.mode)
			}
			if policy.EnforcementEnabled() {
				t.Fatalf("async 通道永不可执行")
			}
			if tc.reason != "" && !contains(policy.Reasons(), tc.reason) {
				t.Fatalf("reasons=%v 缺少 %q", policy.Reasons(), tc.reason)
			}
		})
	}
	if got := Resolve(Input{Lane: LaneAsync, AsyncEnabled: true, DetectionPlan: primaryPlan()}).
		DecideAction("malicious", "block", 0.99); got.Enforceable {
		t.Fatalf("async 判定不得可执行: %+v", got)
	}
}

func TestResolvePerProductPlanOverride(t *testing.T) {
	in := Input{
		Lane: LaneSync, SyncEnabled: true, SemanticDetectionEnabled: true,
		DetectionPlan: shadowPlan(),
		ProductPlans:  map[string]detection.Plan{"claude-code": primaryPlan()},
		Product:       " Claude-Code ",
	}
	policy := Resolve(in)
	if got := policy.Plan(); got.Mode != "primary" {
		t.Fatalf("产品覆盖未生效: %+v", got)
	}
	if policy.DetectionMode() != ModeBlock || !policy.EnforcementEnabled() {
		t.Fatalf("产品覆盖应使同步通道可拦截: mode=%s", policy.DetectionMode())
	}
	other := in
	other.Product = "codex"
	otherPolicy := Resolve(other)
	if otherPolicy.Plan().Mode != "shadow" || otherPolicy.DetectionMode() != ModeObserve {
		t.Fatalf("无覆盖产品应回退基础计划: %+v", otherPolicy.Plan())
	}
}

func TestDecideActionTable(t *testing.T) {
	blocking := Resolve(Input{
		Lane: LaneSync, SyncEnabled: true, SemanticDetectionEnabled: true,
		DetectionPlan: primaryPlan(), MinConfidence: 0.8,
	})
	shadowed := Resolve(Input{
		Lane: LaneSync, SyncEnabled: true, SyncShadow: true, SemanticDetectionEnabled: true,
		DetectionPlan: primaryPlan(), MinConfidence: 0.8,
	})
	cases := []struct {
		name        string
		policy      EffectivePolicy
		verdict     string
		recommended string
		confidence  float64
		action      Action
		enforceable bool
		conflict    bool
	}{
		{"malicious block", blocking, "malicious", "block", 0.95, ActionBlock, true, false},
		{"malicious allow conflict", blocking, "malicious", "allow", 0.95, ActionBlock, true, true},
		{"malicious review conflict", blocking, "malicious", "review", 0.95, ActionBlock, true, true},
		{"malicious no recommendation", blocking, "malicious", "", 0.95, ActionBlock, true, false},
		{"malicious low confidence", blocking, "malicious", "review", 0.79, ActionBlock, false, true},
		{"malicious at floor", blocking, "malicious", "block", 0.8, ActionBlock, true, false},
		{"suspicious escalates to block", blocking, "suspicious", "block", 0.95, ActionBlock, false, false},
		{"suspicious allow", blocking, "suspicious", "allow", 0.95, ActionReview, false, true},
		{"suspicious review", blocking, "suspicious", "review", 0.95, ActionReview, false, false},
		{"benign block escalates", blocking, "benign", "block", 0.95, ActionBlock, false, false},
		{"benign allow", blocking, "benign", "allow", 0.95, ActionAllow, false, false},
		{"undetermined default review", blocking, "undetermined", "", 0.9, ActionReview, false, false},
		{"invalid recommendation", blocking, "malicious", "maybe", 0.95, ActionBlock, true, true},
		{"shadow never enforces", shadowed, "malicious", "block", 0.99, ActionBlock, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.policy.DecideAction(tc.verdict, tc.recommended, tc.confidence)
			if got.Action != tc.action || got.Enforceable != tc.enforceable || got.Conflict != tc.conflict {
				t.Fatalf("got action=%s enforceable=%v conflict=%v，want action=%s enforceable=%v conflict=%v",
					got.Action, got.Enforceable, got.Conflict, tc.action, tc.enforceable, tc.conflict)
			}
		})
	}
}

func TestDecideActionMinConfidenceDefaults(t *testing.T) {
	cases := []struct {
		name       string
		configured float64
		confidence float64
		want       bool
	}{
		{"zero defaults to 0.8", 0, 0.8, true},
		{"zero below default", 0, 0.79, false},
		{"above one defaults to 0.8", 1.1, 0.8, true},
		{"above one below default", 1.1, 0.79, false},
		{"custom floor", 0.9, 0.9, true},
		{"custom floor miss", 0.9, 0.89, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := Resolve(Input{
				Lane: LaneSync, SyncEnabled: true, SemanticDetectionEnabled: true,
				DetectionPlan: primaryPlan(), MinConfidence: tc.configured,
			})
			got := policy.DecideAction("malicious", "block", tc.confidence)
			if got.Enforceable != tc.want {
				t.Fatalf("enforceable=%v want %v (min=%v confidence=%v)",
					got.Enforceable, tc.want, policy.MinConfidence(), tc.confidence)
			}
		})
	}
}

func TestDecideActionReasonsExplainNonEnforcement(t *testing.T) {
	shadowed := Resolve(Input{
		Lane: LaneSync, SyncEnabled: true, SyncShadow: true, SemanticDetectionEnabled: true,
		DetectionPlan: primaryPlan(),
	})
	got := shadowed.DecideAction("malicious", "block", 0.99)
	if !contains(got.Reasons, "sync_shadow") || !contains(got.Reasons, "lane_not_blocking") {
		t.Fatalf("reasons=%v", got.Reasons)
	}
	if got := shadowed.Reasons(); !reflect.DeepEqual(got, []string{"sync_shadow"}) {
		t.Fatalf("policy reasons=%v", got)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
