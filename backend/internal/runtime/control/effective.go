// Package control derives the one effective runtime policy from the customer
// switches, the semantic detection plan and the per-product plan overrides.
//
// It is pure logic with no I/O so the synchronous RPC, the asynchronous
// worker, the console status and tests all evaluate the same rules. The package
// deliberately does not import the judgment domain: callers pass verdict,
// recommendation and status as plain strings.
package control

import (
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// Lane identifies the adjudication channel.
type Lane string

const (
	// LaneSync is the pre-action synchronous RPC. It is the only lane that can
	// become enforceable.
	LaneSync Lane = "sync"
	// LaneAsync is the asynchronous worker. It never enforces because it has no
	// response path to the Agent.
	LaneAsync Lane = "async"
)

// Action is the derived execution action. Verdict is the model's
// classification; the recommended action is only a suggestion.
type Action string

const (
	ActionAllow  Action = "allow"
	ActionReview Action = "review"
	ActionBlock  Action = "block"
)

// Detection mode values returned by EffectivePolicy.DetectionMode.
const (
	ModeOff     = "off"
	ModeObserve = "observe"
	ModeBlock   = "block"
	ModeShadow  = "shadow"
	ModeActive  = "active"
)

// DefaultMinConfidence is applied when the configured value is outside (0,1].
const DefaultMinConfidence = 0.8

// Input is the bounded set of facts needed to resolve one effective policy.
type Input struct {
	Lane                     Lane
	AsyncEnabled             bool
	SyncEnabled              bool
	SyncShadow               bool
	AsyncShadow              bool
	SemanticDetectionEnabled bool
	// DetectionMode optionally overrides the resolved plan mode. Empty means
	// the plan's own mode is authoritative.
	DetectionMode string
	DetectionPlan detection.Plan
	// ProductPlans are complete per-product plan snapshots. A matching override
	// replaces DetectionPlan entirely.
	ProductPlans map[string]detection.Plan
	Product      string
	// MinConfidence is the enforcement confidence floor. Zero or an
	// out-of-range value falls back to DefaultMinConfidence.
	MinConfidence float64
}

// EffectivePolicy is the resolved, immutable policy for one lane and product.
type EffectivePolicy struct {
	lane          Lane
	plan          detection.Plan
	mode          string
	enforcement   bool
	minConfidence float64
	reasons       []string
}

// Lane reports the channel this policy was resolved for.
func (p EffectivePolicy) Lane() Lane { return p.lane }

// EnforcementEnabled reports whether this lane may execute a block at all. The
// asynchronous lane always returns false.
func (p EffectivePolicy) EnforcementEnabled() bool { return p.enforcement }

// DetectionMode reports the lane state: sync is off|observe|block, async is
// off|shadow|active.
func (p EffectivePolicy) DetectionMode() string { return p.mode }

// Plan returns the resolved detection plan, including any product override.
func (p EffectivePolicy) Plan() detection.Plan { return p.plan }

// MinConfidence returns the normalized enforcement confidence floor.
func (p EffectivePolicy) MinConfidence() float64 { return p.minConfidence }

// Reasons returns stable codes explaining why the lane is not fully blocking.
func (p EffectivePolicy) Reasons() []string { return append([]string(nil), p.reasons...) }

// Decision is the derived action for one judgment.
type Decision struct {
	Action      Action
	Enforceable bool
	// Conflict reports that the model's recommendation contradicts the verdict
	// floor (for example malicious + allow). The stricter action still wins.
	Conflict bool
	Reasons  []string
}

// Resolve derives the effective policy. Per-product plan overrides are complete
// snapshots and participate in both lanes' derivation.
func Resolve(in Input) EffectivePolicy {
	plan := detection.PlanForProduct(in.DetectionPlan, in.ProductPlans, in.Product)
	mode := strings.ToLower(strings.TrimSpace(in.DetectionMode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(plan.Mode))
	}
	primary := mode == "primary"
	minConfidence := in.MinConfidence
	if minConfidence <= 0 || minConfidence > 1 {
		minConfidence = DefaultMinConfidence
	}
	policy := EffectivePolicy{
		lane: in.Lane, plan: plan, minConfidence: minConfidence, reasons: []string{},
	}
	if in.Lane == LaneAsync {
		if !in.AsyncEnabled {
			policy.mode = ModeOff
			policy.reasons = append(policy.reasons, "async_disabled")
		} else if in.AsyncShadow {
			policy.mode = ModeShadow
			policy.reasons = append(policy.reasons, "async_shadow")
		} else if !primary {
			policy.mode = ModeShadow
			policy.reasons = append(policy.reasons, "detection_plan_shadow")
		} else {
			policy.mode = ModeActive
		}
		// The asynchronous lane has no response path; a block derived here
		// would describe an action nobody executed.
		policy.enforcement = false
		return policy
	}
	policy.lane = LaneSync
	switch {
	case !in.SyncEnabled:
		policy.mode = ModeOff
		policy.reasons = append(policy.reasons, "sync_disabled")
	case in.SyncShadow:
		policy.mode = ModeObserve
		policy.reasons = append(policy.reasons, "sync_shadow")
	case !in.SemanticDetectionEnabled:
		policy.mode = ModeObserve
		policy.reasons = append(policy.reasons, "semantic_detection_disabled")
	case !primary:
		policy.mode = ModeObserve
		policy.reasons = append(policy.reasons, "detection_plan_shadow")
	default:
		policy.mode = ModeBlock
	}
	policy.enforcement = policy.mode == ModeBlock
	return policy
}

// DecideAction derives the action and enforceability for one judgment. The
// stricter of the verdict floor and the model's recommendation wins, so a model
// can never downgrade a malicious verdict. Enforcement additionally requires a
// blocking policy, a malicious verdict, a block action and sufficient
// confidence. Callers that own judgment status must additionally require a
// successful status before treating Enforceable as executable.
func (p EffectivePolicy) DecideAction(verdict, recommended string, confidence float64) Decision {
	floor := verdictFloor(verdict)
	decision := Decision{Action: floor, Reasons: []string{}}
	if rec, ok := normalizeAction(recommended); ok {
		if actionRank(rec) > actionRank(floor) {
			decision.Action = rec
		}
		if actionRank(rec) < actionRank(floor) {
			decision.Conflict = true
		}
	} else if strings.TrimSpace(recommended) != "" {
		decision.Conflict = true
	}
	decision.Reasons = append(decision.Reasons, p.reasons...)
	switch {
	case !p.enforcement:
		decision.Reasons = append(decision.Reasons, "lane_not_blocking")
	case strings.TrimSpace(verdict) != "malicious":
		decision.Reasons = append(decision.Reasons, "verdict_not_enforceable")
	case decision.Action != ActionBlock:
		decision.Reasons = append(decision.Reasons, "action_not_block")
	case confidence < p.minConfidence:
		decision.Reasons = append(decision.Reasons, "confidence_below_minimum")
	}
	decision.Enforceable = p.enforcement &&
		strings.TrimSpace(verdict) == "malicious" &&
		decision.Action == ActionBlock &&
		confidence >= p.minConfidence
	return decision
}

func actionRank(action Action) int {
	switch action {
	case ActionBlock:
		return 2
	case ActionReview:
		return 1
	default:
		return 0
	}
}

func verdictFloor(verdict string) Action {
	switch strings.TrimSpace(verdict) {
	case "malicious":
		return ActionBlock
	case "suspicious", "undetermined":
		return ActionReview
	default:
		return ActionAllow
	}
}

func normalizeAction(action string) (Action, bool) {
	switch Action(strings.TrimSpace(action)) {
	case ActionAllow:
		return ActionAllow, true
	case ActionReview:
		return ActionReview, true
	case ActionBlock:
		return ActionBlock, true
	default:
		return "", false
	}
}
