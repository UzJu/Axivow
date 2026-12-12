package judgment

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// budgetHardLimitMultiplier bounds how far a session may exceed the soft
// budget before model calls stop entirely. Only an operator-configured
// economy profile can extend past it.
const budgetHardLimitMultiplier = 2

// sessionBudgetError carries the numbers behind a hard budget stop so the
// persisted rationale can tell the operator what actually happened.
type sessionBudgetError struct {
	Used      int
	SoftLimit int
	HardLimit int
	Window    time.Duration
}

func (e *sessionBudgetError) Error() string {
	return fmt.Sprintf(
		"session_token_budget_exceeded: used %d, soft %d, hard %d in %s",
		e.Used, e.SoftLimit, e.HardLimit, e.Window)
}

func (e *sessionBudgetError) Unwrap() error { return errSessionTokenBudget }

type budgetDecision struct {
	Used      int
	SoftLimit int
	HardLimit int
	Window    time.Duration
	Pressure  bool
	Economy   bool
	Stop      bool
}

// budgetDecision maps window usage onto the degradation ladder. session_end is
// the one guaranteed wrap-up pass; alert-triggered jobs carry bounded,
// rule-driven context and are excluded too.
func (r *Runner) budgetDecision(ctx context.Context, job Job, plan detection.Plan) budgetDecision {
	budget := r.sessionTokenBudget(plan)
	if budget <= 0 || job.TriggerKind == TriggerSessionEnd || job.AlertID != "" {
		return budgetDecision{}
	}
	reader, ok := r.Store.(interface {
		SessionJudgmentTokensSince(context.Context, string, string, time.Time) (int, error)
	})
	if !ok {
		return budgetDecision{}
	}
	window := detection.DefaultBudgetWindow
	used, err := reader.SessionJudgmentTokensSince(ctx, job.OrganizationID, job.SessionID, r.now().Add(-window))
	if err != nil {
		return budgetDecision{}
	}
	hard := budget * budgetHardLimitMultiplier
	decision := budgetDecision{Used: used, SoftLimit: budget, HardLimit: hard, Window: window}
	if used < budget {
		return decision
	}
	decision.Pressure = true
	economy := strings.TrimSpace(r.Config.EconomyProfileID)
	if economy == "" && used >= hard {
		decision.Stop = true
		return decision
	}
	decision.Economy = economy != ""
	return decision
}

// applyPressure narrows the plan to the cheapest safe pass without changing
// what counts as evidence or what may become a verdict.
func applyPressure(plan detection.Plan) detection.Plan {
	plan.DeepEnabled = false
	plan.DeepMaxFacts = plan.MaxFactsFor(detection.PassFast)
	return plan
}

type detectionStateReader interface {
	SessionDetectionState(context.Context, string, string) (detection.SemanticState, error)
}

type sessionEventsCursorReader interface {
	SessionEventsAfterCursor(context.Context, string, string, time.Time, int64, string, int) ([]runtime.StoredEvent, error)
}

type sessionCursorAnchorReader interface {
	SessionCursorAnchorExists(context.Context, string, string, time.Time, int64, string) (bool, error)
}

// fullPassPriorState loads the persisted semantic state for a full pass so the
// carry-forward pass keeps the goal anchor after the window rewinds. The state
// is an index, never evidence, and a missing state just means no carry.
func (r *Runner) fullPassPriorState(ctx context.Context, job Job) *detection.SemanticState {
	stateReader, ok := r.Store.(detectionStateReader)
	if !ok {
		return nil
	}
	prior, err := stateReader.SessionDetectionState(ctx, job.OrganizationID, job.SessionID)
	if err != nil || prior.Version == "" {
		return nil
	}
	return &prior
}

// incrementalOverlapWindow rewinds the incremental read cursor. Events can be
// ingested out of observed_at order (a delayed flush, a replayed spool), and a
// pure (observed_at, sequence, id) cursor would skip such an event forever.
// Re-reading a bounded overlap re-admits late events; findings merge
// idempotently, and the persisted cursor still only moves forward. The overlap
// is a safety window, not a full pass.
const incrementalOverlapWindow = 2 * time.Minute

// incrementalContext returns prior state and delta events when a delta pass is
// safe. A nil prior means the caller must run the full window pass.
func (r *Runner) incrementalContext(ctx context.Context, job Job, plan detection.Plan) (*detection.SemanticState, []runtime.StoredEvent) {
	if r.Config.IncrementalDisabled || job.AlertID != "" || fullPassTrigger(string(job.TriggerKind)) {
		return nil, nil
	}
	stateReader, ok := r.Store.(detectionStateReader)
	if !ok {
		return nil, nil
	}
	prior, err := stateReader.SessionDetectionState(ctx, job.OrganizationID, job.SessionID)
	if err != nil || prior.Version == "" {
		return nil, nil
	}
	eventReader, ok := r.Store.(sessionEventsCursorReader)
	if !ok {
		return nil, nil
	}
	// Read from a rewound cursor so an event that arrived late with an earlier
	// observed_at still enters a bounded number of incremental passes. The
	// sequence floor of -1 keeps events at the rewound instant inclusive.
	readObservedAt := prior.LastJudgedObservedAt
	readSequence := prior.LastJudgedSequence
	if !readObservedAt.IsZero() {
		readObservedAt = readObservedAt.Add(-incrementalOverlapWindow)
		readSequence = -1
	}
	delta, err := eventReader.SessionEventsAfterCursor(
		ctx, job.OrganizationID, job.SessionID,
		readObservedAt, readSequence, "", 200)
	if err != nil || len(delta) == 0 {
		return nil, nil
	}
	delta = dedupeStoredEvents(delta)
	if !containsEventID(delta, job.EventID) {
		return nil, nil
	}
	if anchor, ok := r.Store.(sessionCursorAnchorReader); ok && prior.LastJudgedEventID != "" {
		exists, anchorErr := anchor.SessionCursorAnchorExists(
			ctx, job.OrganizationID, job.SessionID,
			prior.LastJudgedObservedAt, prior.LastJudgedSequence, prior.LastJudgedEventID)
		if anchorErr != nil || !exists {
			return nil, nil
		}
	}
	if plan.FullPassDue(string(job.TriggerKind), &prior, len(delta), r.now()) {
		return nil, nil
	}
	return &prior, delta
}

// dedupeStoredEvents keeps the first occurrence of each storage event id so an
// overlapping read can never present the same event twice in one delta.
func dedupeStoredEvents(events []runtime.StoredEvent) []runtime.StoredEvent {
	seen := make(map[string]struct{}, len(events))
	out := events[:0]
	for _, event := range events {
		key := event.StorageID
		if key == "" {
			key = event.EventID
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, event)
	}
	return out
}

func fullPassTrigger(trigger string) bool {
	switch strings.ToLower(trigger) {
	case "session_end", "session_timeout", "alert", "interval", "deep":
		return true
	}
	return false
}

func containsEventID(events []runtime.StoredEvent, eventID string) bool {
	for _, event := range events {
		if event.EventID == eventID {
			return true
		}
	}
	return false
}
