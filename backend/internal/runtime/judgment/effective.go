package judgment

import "strings"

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

func actionRank(action EffectiveAction) int {
	switch action {
	case EffectiveBlock:
		return 2
	case EffectiveReview:
		return 1
	default:
		return 0
	}
}

func verdictFloor(verdict Verdict) EffectiveAction {
	switch verdict {
	case VerdictMalicious:
		return EffectiveBlock
	case VerdictSuspicious, VerdictUndetermined:
		return EffectiveReview
	default:
		return EffectiveAllow
	}
}

func normalizeAction(action string) (EffectiveAction, bool) {
	switch EffectiveAction(strings.TrimSpace(action)) {
	case EffectiveAllow:
		return EffectiveAllow, true
	case EffectiveReview:
		return EffectiveReview, true
	case EffectiveBlock:
		return EffectiveBlock, true
	default:
		return "", false
	}
}

// DeriveEffective is pure and shared by the synchronous RPC, worker and tests.
// The stricter of the verdict floor and the model's recommendation wins, so a
// model can never downgrade a malicious verdict to allow. A missing or invalid
// recommendation falls back to the floor. Enforcement additionally requires a
// successful malicious verdict, sufficient confidence, non-shadow execution and
// an enabled synchronous policy.
func DeriveEffective(j Judgment, minConfidence float64, syncEnabled, shadow bool) EffectiveDecision {
	floor := verdictFloor(j.Verdict)
	decision := EffectiveDecision{
		Action:           floor,
		Shadow:           shadow || j.Shadow,
		SemanticsVersion: SemanticsVersion,
	}
	if recommended, ok := normalizeAction(j.RecommendedAction); ok {
		if actionRank(recommended) > actionRank(floor) {
			decision.Action = recommended
		}
		if actionRank(recommended) < actionRank(floor) {
			decision.SemanticConflict = true
		}
	} else if strings.TrimSpace(j.RecommendedAction) != "" {
		decision.SemanticConflict = true
	}
	if minConfidence <= 0 || minConfidence > 1 {
		minConfidence = 0.8
	}
	decision.Enforceable = !decision.Shadow &&
		syncEnabled &&
		j.Status == StatusSucceeded &&
		j.Verdict == VerdictMalicious &&
		decision.Action == EffectiveBlock &&
		j.Confidence >= minConfidence
	return decision
}
