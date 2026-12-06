package judgment

import (
	"context"
	"fmt"
	"strings"
	"time"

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
	budget := planBudget(plan)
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
