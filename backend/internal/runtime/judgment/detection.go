package judgment

import (
	"context"
	"errors"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

var errSessionTokenBudget = errors.New("session_token_budget_exceeded")

// evaluateDetection runs the AI semantic full-chain analyzer for one session
// event. Findings are the primary result; the Judgment row is the bounded
// projection used by the existing agent/alert pipeline.
func (r *Runner) evaluateDetection(ctx context.Context, job Job, alert runtime.Alert, rollout detection.RolloutDecision) (Judgment, error) {
	detectionStore, ok := r.Store.(detection.Store)
	if !ok {
		return Judgment{}, fmt.Errorf("研判存储不支持检测结论持久化")
	}
	if rollout.Source == detection.DecisionSourceRollout {
		detectionStore = experimentFindingStore{
			Store: detectionStore, experimentID: rollout.ExperimentID, arm: string(rollout.Arm),
		}
	}
	// The effective plan is a complete per-product snapshot when one is
	// configured; otherwise it is the base plan. Its session token budget also
	// bounds the per-product pass.
	plan := r.PlanForProduct(alert.Scope.AgentProduct)
	var budgetRoute []string
	decision := r.budgetDecision(ctx, job, plan)
	if decision.Stop {
		return Judgment{}, &sessionBudgetError{
			Used: decision.Used, SoftLimit: decision.SoftLimit,
			HardLimit: decision.HardLimit, Window: decision.Window,
		}
	}
	if decision.Pressure {
		plan = applyPressure(plan)
		budgetRoute = append(budgetRoute, "degraded")
		if decision.Economy {
			budgetRoute = append(budgetRoute, "economy_profile")
		}
	}
	prior, events := r.incrementalContext(ctx, job, plan)
	var carryPrior *detection.SemanticState
	if prior == nil {
		// A full pass still needs the persisted goals: the prompt usually left
		// the rewound window long ago, and without the carried intent every
		// long session would report a false user_prompt coverage gap.
		carryPrior = r.fullPassPriorState(ctx, job)
		var loadErr error
		events, loadErr = r.detectionEvents(ctx, job)
		if loadErr != nil {
			return Judgment{}, loadErr
		}
	}
	analyzerConfig := analyzerConfigForPolicy(r.Config.DataPolicy, r.Config.ContentSources, r.modelInputBudget(r.Config.ProfileID), r.Config.ProfileID)
	if decision.Economy {
		analyzerConfig.ProfileID = r.Config.EconomyProfileID
	}
	var embedder detection.Embedder
	if plan.EmbeddingProfile != "" && r.EmbeddingSource != nil {
		embedder = detectionEmbedderAdapter{source: r.EmbeddingSource, profileID: plan.EmbeddingProfile}
	}
	engine := &detection.Engine{
		Analyzer: &detection.Analyzer{
			Models: func() (detection.Model, error) {
				return detectionModelAdapter{source: r.Models}, nil
			},
			Config: analyzerConfig,
			Logger: r.Logger,
		},
		Store: detectionStore, Plan: plan, Embedder: embedder, Logger: r.Logger, Now: r.Now,
	}
	var result detection.SessionResult
	var err error
	if prior != nil {
		result, err = engine.AnalyzeSessionIncremental(ctx, job.OrganizationID, job.SessionID, job.EventID, events, string(job.TriggerKind), *prior)
	} else if carryPrior != nil {
		result, err = engine.AnalyzeSessionCarry(ctx, job.OrganizationID, job.SessionID, job.EventID, events, string(job.TriggerKind), *carryPrior)
	} else {
		result, err = engine.AnalyzeSession(ctx, job.OrganizationID, job.SessionID, job.EventID, events, string(job.TriggerKind))
	}
	if err != nil {
		return Judgment{}, err
	}
	result.BudgetRoute = append(result.BudgetRoute, budgetRoute...)
	if !result.Analyzed && (result.SkippedByGate || result.SkippedBySampling) {
		now := r.now()
		reason := "risk_gate_skipped"
		if result.SkippedBySampling {
			reason = "sampling_skipped"
		}
		skipped := Judgment{
			OrganizationID: job.OrganizationID, AlertID: job.AlertID, EventID: job.EventID,
			SessionID: job.SessionID, EndpointID: alert.Scope.EndpointID,
			ControlPoint: alert.ControlPoint, PolicyVersion: job.PolicyVersion,
			TriggerKind: job.TriggerKind, Status: StatusSkipped, Verdict: VerdictUndetermined,
			Rationale: "检测计划跳过本次事件：" + reason, ErrorCode: reason,
			Shadow:        job.Shadow || r.Config.Shadow || plan.Mode != "primary",
			PromptVersion: detection.PromptVersion, ContextVersion: detection.ContextVersion,
			ModelProfile: analyzerConfig.ProfileID, CreatedAt: now, UpdatedAt: now,
			ContextCoverage: coverageJSONFor(result, string(job.TriggerKind)),
		}
		ApplyRolloutDecision(&skipped, rollout)
		return skipped, nil
	}
	return r.detectionJudgment(result, job, alert, plan, rollout), nil
}

// detectionEvents bounds fact extraction to a recent window when the store
// supports it, while preserving the triggering event.
func (r *Runner) detectionEvents(ctx context.Context, job Job) ([]runtime.StoredEvent, error) {
	if reader, ok := r.Store.(interface {
		SessionEventsRecent(context.Context, string, string, int) ([]runtime.StoredEvent, error)
	}); ok {
		events, err := reader.SessionEventsRecent(ctx, job.OrganizationID, job.SessionID, 600)
		if err == nil {
			for _, event := range events {
				if event.EventID == job.EventID {
					return events, nil
				}
			}
		}
	}
	events, err := r.Store.SessionEvents(ctx, job.OrganizationID, job.SessionID)
	if err != nil {
		return nil, fmt.Errorf("读取会话事件: %w", err)
	}
	return events, nil
}
