package judgment

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// coverageJSONFor renders the semantic context coverage. path/trigger make the
// detection route explicit to the console; dropped_evidence_or_findings keeps
// validation loss observable.
func coverageJSONFor(result detection.SessionResult, trigger string) []byte {
	payload := map[string]any{
		"schema_version": "coverage-3", "scope": "semantic_facts",
		"path": "semantic", "trigger": trigger,
		"coverage": result.Coverage, "facts": result.Facts,
		"graph_nodes": result.GraphNodes, "graph_edges": result.GraphEdges,
		"flow_signals": result.FlowSignals, "pass": result.Pass,
		"findings": len(result.Findings), "skipped_gate": result.SkippedByGate,
		"skipped_sampling":             result.SkippedBySampling,
		"analyzed":                     result.Analyzed,
		"dropped_evidence_or_findings": result.Dropped,
	}
	if result.PersistenceSkipped != "" {
		payload["persistence_skipped"] = result.PersistenceSkipped
	}
	if result.PassMode != "" {
		payload["pass_mode"] = result.PassMode
		payload["delta_events"] = result.DeltaEvents
		payload["prior_state"] = result.PriorStateUsed
	}
	if len(result.BudgetRoute) > 0 {
		payload["budget_route"] = result.BudgetRoute
	}
	raw, _ := json.Marshal(payload)
	return raw
}

// hasReviewFinding reports whether the pass retained a conclusion that needs a
// human decision. Such a session must never be projected as benign.
func hasReviewFinding(findings []detection.Finding) bool {
	for _, finding := range findings {
		if finding.Verdict == detection.VerdictUndetermined ||
			finding.Status == detection.StatusNeedsReview ||
			finding.Status == detection.StatusInsufficientContext {
			return true
		}
	}
	return false
}

func toJudgmentVerdict(verdict detection.FindingVerdict) Verdict {
	switch verdict {
	case detection.VerdictMalicious:
		return VerdictMalicious
	case detection.VerdictSuspicious:
		return VerdictSuspicious
	case detection.VerdictBenign:
		return VerdictBenign
	default:
		return VerdictUndetermined
	}
}

func findingCategories(findings []detection.Finding) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, finding := range findings {
		if finding.Verdict == detection.VerdictBenign || finding.Verdict == detection.VerdictUndetermined {
			continue
		}
		if seen[string(finding.Family)] {
			continue
		}
		seen[string(finding.Family)] = true
		out = append(out, string(finding.Family))
	}
	return out
}

func evidenceFromFindings(findings []detection.Finding) []Evidence {
	seen := map[string]bool{}
	out := []Evidence{}
	for _, finding := range findings {
		if finding.Verdict == detection.VerdictBenign {
			continue
		}
		for _, item := range finding.Evidence {
			key := item.EventID + "\x00" + item.Quote
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Evidence{EventID: item.EventID, Quote: item.Quote})
			if len(out) >= 20 {
				return out
			}
		}
	}
	return out
}

func allMissingContext(findings []detection.Finding, coverage detection.Coverage) []string {
	out := append([]string(nil), coverage.Missing...)
	// Truncation reasons are also context gaps: the model saw a bounded or
	// degraded view even though no decisive field is absent.
	out = append(out, coverage.TruncationReasons...)
	for _, finding := range findings {
		out = append(out, finding.MissingContext...)
	}
	seen := map[string]bool{}
	unique := out[:0]
	for _, field := range out {
		field = strings.TrimSpace(field)
		if field == "" || seen[field] {
			continue
		}
		seen[field] = true
		unique = append(unique, field)
	}
	if len(unique) > 20 {
		unique = unique[:20]
	}
	return unique
}

// detectionShadow is the single shadow rule for semantic detection. A plan in
// shadow mode only persists findings and never reaches the execution path, and
// the console derives blocking_state from the same condition, so the rule must
// hold for every trigger kind rather than only continuous session events.
func detectionShadow(configuredShadow bool, job Job, plan detection.Plan) bool {
	return configuredShadow || job.Shadow || plan.Mode != "primary"
}

// semanticShadowForChannel selects the channel's own shadow switch. The
// synchronous RPC is governed by the blocking shadow (`shadow`): it decides
// whether the Agent may enforce. The asynchronous pipeline is governed by the
// customer-facing async switch (`shadow_enabled`): it decides whether alerts are
// informational only. A plan in shadow mode stages semantic rollout and applies
// to both channels; the other channel's switch must never leak across.
func semanticShadowForChannel(sync bool, config Config, job Job, plan detection.Plan) bool {
	if sync {
		return detectionShadow(config.Shadow, job, plan)
	}
	return detectionShadow(config.ShadowEnabled, job, plan)
}

// detectionJudgment projects a semantic detection result onto the existing
// judgment shape. Shadow is derived by the caller for its channel; a judgment
// in shadow mode never enters the execution path.
func (r *Runner) detectionJudgment(result detection.SessionResult, job Job, alert runtime.Alert, plan detection.Plan, rollout detection.RolloutDecision, shadow bool) Judgment {
	now := r.now()
	promptVersion := result.PromptVersion
	if promptVersion == "" {
		promptVersion = detection.PromptVersion
	}
	modelProfile := result.ModelProfile
	if modelProfile == "" {
		modelProfile = r.Config.ProfileID
	}
	judgment := Judgment{
		OrganizationID: job.OrganizationID, AlertID: job.AlertID, EventID: job.EventID,
		SessionID: job.SessionID, EndpointID: alert.Scope.EndpointID,
		ControlPoint: alert.ControlPoint, PolicyVersion: job.PolicyVersion,
		TriggerKind: job.TriggerKind, CreatedAt: now, UpdatedAt: now,
		PromptVersion: promptVersion, ContextVersion: detection.ContextVersion,
		ModelProfile: modelProfile, ModelName: result.ModelName,
		ContextHash: result.ContextHash, InputTokens: result.InputTokens, OutputTokens: result.OutputTokens,
		LatencyMS: result.LatencyMS,
	}
	judgment.Shadow = shadow
	top, positive := detection.TopFinding(result.Findings)
	if positive {
		judgment.Verdict = toJudgmentVerdict(top.Verdict)
		judgment.RiskScore = top.RiskScore
		judgment.Confidence = top.Confidence
		judgment.DetectionName = top.DetectionName
		judgment.Rationale = top.Rationale
		if judgment.Rationale == "" {
			judgment.Rationale = top.Summary
		}
		judgment.Categories = findingCategories(result.Findings)
		judgment.Evidence = evidenceFromFindings(result.Findings)
		judgment.MissingContext = allMissingContext(result.Findings, result.Coverage)
		judgment.RecommendedAction = "review"
		if top.Verdict == detection.VerdictMalicious && top.RiskScore >= 70 && top.Confidence >= r.Config.MinConfidence {
			judgment.RecommendedAction = "block"
		}
		judgment.Status = StatusSucceeded
		if top.Verdict == detection.VerdictUndetermined || top.Status == detection.StatusInsufficientContext || top.Status == detection.StatusConflict {
			judgment.Status = StatusUndetermined
			judgment.Verdict = VerdictUndetermined
		}
	} else {
		incomplete := result.Coverage.State != detection.CoverageComplete
		decisiveGap := detection.HasDecisiveGap(result.Coverage)
		switch {
		case hasReviewFinding(result.Findings) || decisiveGap || !result.Analyzed:
			// Intent or decisive evidence is unavailable, or the model did not
			// run. No amount of shadow mode makes a benign verdict honest here.
			judgment.Verdict = VerdictUndetermined
			judgment.Status = StatusUndetermined
			judgment.Rationale = "检测覆盖不完整，不能判定为安全"
			if !decisiveGap && hasReviewFinding(result.Findings) {
				judgment.Rationale = "语义检测保留了需人工复核的结论，不能判定为安全"
			}
			judgment.Confidence = 0.3
			judgment.RecommendedAction = "review"
			judgment.MissingContext = allMissingContext(result.Findings, result.Coverage)
		case incomplete && shadow:
			// Shadow mode reports the model's real conclusion. Bounded selection,
			// ignored control events and incremental deltas are recorded as gaps
			// and lower confidence, but they must not turn every shadow result
			// into "undetermined".
			judgment.Verdict = VerdictBenign
			judgment.Status = StatusSucceeded
			judgment.Confidence = plan.BenignConfidenceOrDefault()
			if judgment.Confidence > 0.5 {
				judgment.Confidence = 0.5
			}
			judgment.Rationale = "影子研判未发现风险；检测覆盖不完整（有裁剪或未解析事件），结论仅基于可见证据"
			judgment.RecommendedAction = "allow"
			judgment.MissingContext = allMissingContext(result.Findings, result.Coverage)
		case incomplete:
			judgment.Verdict = VerdictUndetermined
			judgment.Status = StatusUndetermined
			judgment.Rationale = "检测覆盖不完整，不能判定为安全"
			judgment.Confidence = 0.3
			judgment.RecommendedAction = "review"
			judgment.MissingContext = allMissingContext(result.Findings, result.Coverage)
		default:
			judgment.Verdict = VerdictBenign
			judgment.Status = StatusSucceeded
			judgment.Confidence = plan.BenignConfidenceOrDefault()
			judgment.Rationale = "AI 全链路语义检测未发现风险"
			judgment.RecommendedAction = "allow"
		}
		judgment.RiskScore = 0
	}
	judgment.ContextCoverage = coverageJSONFor(result, string(job.TriggerKind))
	effective := DeriveEffective(judgment, r.Config.MinConfidence, r.Config.SyncEnabled, judgment.Shadow)
	judgment.EffectiveAction = string(effective.Action)
	judgment.Enforceable = effective.Enforceable
	judgment.SemanticsVersion = effective.SemanticsVersion
	ApplyRolloutDecision(&judgment, rollout)
	return judgment
}

// syncSemanticFailure converts a bounded synchronous analyzer failure into an
// explicit failed judgment. It never runs a second model call: the event is
// recorded as a coverage gap and the asynchronous deep pass still analyzes the
// session. When the organization selected failure_mode=closed, the RPC layer
// turns this failed judgment into an enforceable deny.
func (r *Runner) syncSemanticFailure(alert runtime.Alert, eventID, policyVersion string, shadow bool, rollout detection.RolloutDecision, err error) Judgment {
	now := r.now()
	code := "sync_semantic_failed"
	switch {
	case errors.Is(err, modelprovider.ErrContextOverflow):
		// Local budget prechecks and upstream "context too long" responses are
		// the same failure class, distinct from a generic model failure.
		code = "context_overflow"
	case errors.Is(err, context.DeadlineExceeded):
		code = "sync_semantic_timeout"
	case errors.Is(err, context.Canceled):
		code = "sync_semantic_canceled"
	case strings.Contains(err.Error(), "model_output_truncated"):
		// A length-truncated reply is a bounded-budget miss, not a malformed
		// model answer. Keeping the classes distinct makes the response cap and
		// the parser separately observable.
		code = "sync_semantic_truncated"
	case strings.Contains(err.Error(), "invalid_model_output"),
		strings.Contains(err.Error(), "model_invalid_output"):
		code = "sync_semantic_invalid_output"
	}
	profileID := strings.TrimSpace(r.Config.SyncProfileID)
	if profileID == "" {
		profileID = r.Config.ProfileID
	}
	judgment := Judgment{
		OrganizationID:    alert.OrganizationID,
		EventID:           eventID,
		SessionID:         strings.TrimSpace(alert.Scope.RuntimeSessionID),
		EndpointID:        alert.Scope.EndpointID,
		ControlPoint:      alert.ControlPoint,
		PolicyVersion:     policyVersion,
		TriggerKind:       TriggerPolicyDecision,
		Status:            StatusFailed,
		Verdict:           VerdictUndetermined,
		ErrorCode:         code,
		Rationale:         "同步语义研判未完成：" + code,
		RecommendedAction: "review",
		Shadow:            shadow,
		PromptVersion:     detection.SyncPromptVersion,
		ContextVersion:    detection.ContextVersion,
		ModelProfile:      profileID,
		MissingContext:    []string{code},
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if raw, marshalErr := json.Marshal(map[string]any{
		"schema_version": "coverage-3", "scope": "semantic_facts", "path": "semantic",
		"trigger": string(TriggerPolicyDecision), "analyzed": false, "error": code, "findings": 0,
	}); marshalErr == nil {
		judgment.ContextCoverage = raw
	}
	effective := DeriveEffective(judgment, r.Config.MinConfidence, r.Config.SyncEnabled, judgment.Shadow)
	judgment.EffectiveAction = string(effective.Action)
	judgment.Enforceable = effective.Enforceable
	judgment.SemanticsVersion = effective.SemanticsVersion
	ApplyRolloutDecision(&judgment, rollout)
	return judgment
}

// EvaluateSemantic runs the fast semantic pass for the synchronous gRPC path.
// It uses the request's bounded event window, never waits for a database
// snapshot, and returns an explicit failed judgment on analyzer errors: the
// legacy event-window path is not re-run, so the caller always sees one model
// conclusion (or one recorded failure) per request.
func (r *Runner) EvaluateSemantic(ctx context.Context, alert runtime.Alert, events []runtime.StoredEvent, eventID, policyVersion string, shadow bool) (Judgment, bool) {
	if !r.Config.SemanticDetectionEnabled || len(events) == 0 {
		return Judgment{}, false
	}
	nativeSessionID := strings.TrimSpace(alert.Scope.SessionID)
	if nativeSessionID == "" {
		nativeSessionID = strings.TrimSpace(alert.Scope.RuntimeSessionID)
	}
	rollout := r.ResolveSessionRollout(ctx, alert.OrganizationID, detection.RolloutScope{
		AgentProduct: alert.Scope.AgentProduct,
		EndpointID:   alert.Scope.EndpointID,
	}, nativeSessionID)
	policy := r.EffectivePolicyForProduct(alert.Scope.AgentProduct)
	plan := policy.Plan()
	profileID := strings.TrimSpace(r.Config.SyncProfileID)
	if profileID == "" {
		profileID = r.Config.ProfileID
	}
	analyzerConfig := analyzerConfigForPolicy(r.Config.DataPolicy, r.Config.ContentSources, r.modelInputBudget(profileID), profileID)
	engine := &detection.Engine{
		Analyzer: &detection.Analyzer{
			Models:          func() (detection.Model, error) { return detectionModelAdapter{source: r.Models}, nil },
			Config:          analyzerConfig,
			Logger:          r.Logger,
			Sync:            true,
			MaxOutputTokens: detection.DefaultSyncOutputTokens,
		},
		Plan: plan, Logger: r.Logger, Now: r.Now,
	}
	sessionID := strings.TrimSpace(alert.Scope.RuntimeSessionID)
	// Build the job before the call so the success and failure paths share one
	// channel shadow derivation. Passing the raw request flag into the failure
	// path ignored a shadow detection plan, which let failure_mode=closed turn a
	// staged rollout into an enforceable deny.
	job := Job{OrganizationID: alert.OrganizationID, AlertID: alert.ID, EventID: eventID,
		SessionID: sessionID, TriggerKind: TriggerPolicyDecision, PolicyVersion: policyVersion, Shadow: shadow}
	channelShadow := semanticShadowForChannel(true, r.Config, job, plan)
	// Findings, graph and state stay on the synchronous path so family
	// detection, quality metrics and campaigns do not miss inline judgments.
	// Persist only into the resolved internal session id.
	detectionStore, persistenceSkipped := r.semanticDetectionStore(sessionID, rollout)
	engine.Store = detectionStore
	result, err := engine.AnalyzeSessionSync(ctx, alert.OrganizationID, sessionID, eventID, events, string(TriggerPolicyDecision))
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("同步语义检测失败，不再回退 legacy", "event_id", eventID, "error", err)
		}
		return r.syncSemanticFailure(alert, eventID, policyVersion, channelShadow, rollout, err), true
	}
	result.PersistenceSkipped = persistenceSkipped
	judgment := r.detectionJudgment(result, job, alert, plan, rollout, channelShadow)
	if !result.Analyzed {
		judgment.Status = StatusSkipped
		judgment.Verdict = VerdictUndetermined
		judgment.ErrorCode = skippedJudgmentErrorCode(result)
		judgment.Rationale = "同步快速语义检测跳过本次事件"
	}
	return judgment, true
}

// skippedJudgmentErrorCode names why the synchronous detection pass produced
// no conclusion. Sampling and the risk gate are different cost controls and
// stay distinguishable in the persisted error code.
func skippedJudgmentErrorCode(result detection.SessionResult) string {
	if result.SkippedBySampling {
		return "sampling_skipped"
	}
	return "risk_gate_skipped"
}

// semanticDetectionStore resolves the persistence port for the synchronous
// path. It refuses to persist without an internal session id (the findings and
// graph tables are keyed by agent_sessions.id) and reports why persistence was
// skipped instead of writing empty-session rows.
func (r *Runner) semanticDetectionStore(sessionID string, rollout detection.RolloutDecision) (detection.Store, string) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, "session_id_missing"
	}
	if r.Store == nil {
		return nil, "store_missing"
	}
	store, ok := r.Store.(detection.Store)
	if !ok {
		return nil, "store_not_supported"
	}
	if rollout.Source == detection.DecisionSourceRollout {
		store = experimentFindingStore{Store: store, experimentID: rollout.ExperimentID, arm: string(rollout.Arm)}
	}
	return store, ""
}
