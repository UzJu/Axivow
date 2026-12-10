package judgment

import (
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/control"
)

// EffectiveAction is the action the platform is willing to enforce for one
// judgment. Verdict is the model's classification; recommended_action is only
// a suggestion. DeriveEffective combines them with the policy's confidence and
// shadow settings so the Agent never has to reinterpret model text.
type EffectiveAction string

const (
	EffectiveAllow  EffectiveAction = "allow"
	EffectiveReview EffectiveAction = "review"
	EffectiveBlock  EffectiveAction = "block"
)

// SemanticsVersion identifies the effective-action contract. Agents must fall
// back to legacy verdict/confidence behavior when this version is absent.
const SemanticsVersion = "runtime-effective-1"

// EffectiveDecision is the backend-authoritative execution view of a judgment.
type EffectiveDecision struct {
	Action           EffectiveAction
	Enforceable      bool
	Shadow           bool
	SemanticConflict bool
	SemanticsVersion string
}

// ApplyFailureClosed turns a failed synchronous judgment into an enforceable
// deny when the organization chose failure_mode=closed. The Agent's local
// failure matrix covers "backend unreachable"; this covers an answered RPC that
// could not produce a verdict. Shadow or non-failed results are untouched, and
// a gating skip is a deliberate no-run rather than a failure.
func ApplyFailureClosed(item *Judgment, config Config) {
	if item == nil || config.FailureMode != "closed" || !config.SyncEnabled || item.Shadow {
		return
	}
	if item.Status != StatusFailed {
		return
	}
	item.EffectiveAction = string(EffectiveBlock)
	item.Enforceable = true
	item.Rationale = strings.TrimSpace(item.Rationale + "；失败关闭：同步研判未完成，按拒绝执行")
}

// AsyncJudgmentNeverEnforces keeps execution authority with the synchronous
// RPC. The asynchronous worker has no response path to the Agent, so an
// enforceable block derived there would describe a decision nobody executed.
func AsyncJudgmentNeverEnforces(j Judgment) Judgment {
	j.Enforceable = false
	if EffectiveAction(j.EffectiveAction) == EffectiveBlock {
		j.EffectiveAction = string(EffectiveReview)
	}
	return j
}

// DeriveEffective is pure and shared by the synchronous RPC, worker and tests.
// The action rules live in control.EffectivePolicy so every channel derives
// them from one place; this wrapper keeps the judgment signature and adds the
// status requirement that only a successful judgment may enforce.
func DeriveEffective(j Judgment, minConfidence float64, syncEnabled, shadow bool) EffectiveDecision {
	combinedShadow := shadow || j.Shadow
	policy := control.Resolve(control.Input{
		Lane:                     control.LaneSync,
		SyncEnabled:              syncEnabled,
		SyncShadow:               combinedShadow,
		SemanticDetectionEnabled: true,
		DetectionMode:            "primary",
		MinConfidence:            minConfidence,
	})
	decision := policy.DecideAction(string(j.Verdict), j.RecommendedAction, j.Confidence)
	return EffectiveDecision{
		Action:           EffectiveAction(decision.Action),
		Enforceable:      decision.Enforceable && j.Status == StatusSucceeded,
		Shadow:           combinedShadow,
		SemanticConflict: decision.Conflict,
		SemanticsVersion: SemanticsVersion,
	}
}
