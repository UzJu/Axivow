package judgment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

var errSessionTokenBudget = errors.New("session_token_budget_exceeded")

func planBudget(plan detection.Plan) int {
	if plan.MaxTokensPerSession > 0 {
		return plan.MaxTokensPerSession
	}
	return detection.DefaultPlan().MaxTokensPerSession
}

// detectionModelAdapter lets the detection package use the same model source
// as judgment without importing modelprovider into the analyzer.
// EmbeddingModel is the provider-backed L2 surface. *modelprovider.Service
// implements it; tests may provide a deterministic fake.
type EmbeddingModel interface {
	Embed(ctx context.Context, profileID string, texts []string) ([][]float32, error)
}

// EmbeddingSource resolves the current embedding provider on each analysis.
type EmbeddingSource func() (EmbeddingModel, error)

type detectionEmbedderAdapter struct {
	source    EmbeddingSource
	profileID string
}

func (a detectionEmbedderAdapter) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if a.source == nil || a.profileID == "" {
		return nil, fmt.Errorf("embedding_source_missing")
	}
	model, err := a.source()
	if err != nil {
		return nil, err
	}
	return model.Embed(ctx, a.profileID, texts)
}

type detectionModelAdapter struct {
	source ModelSource
}

func (a detectionModelAdapter) Generate(ctx context.Context, profileID, system, input string) (detection.ModelResult, error) {
	if a.source == nil {
		return detection.ModelResult{}, fmt.Errorf("model_source_missing")
	}
	model, err := a.source()
	if err != nil {
		return detection.ModelResult{}, err
	}
	result, err := model.Generate(ctx, profileID, system, input)
	if err != nil {
		return detection.ModelResult{}, err
	}
	return detection.ModelResult{
		Text: result.Text, ModelName: profileID,
		InputTokens: result.InputTokens, OutputTokens: result.OutputTokens,
	}, nil
}

// GenerateLimited forwards the synchronous per-call output cap when the model
// implementation supports it. Fakes and other implementations fall back to
// the shared Generate path.
func (a detectionModelAdapter) GenerateLimited(ctx context.Context, profileID, system, input string, maxOutputTokens int) (detection.ModelResult, error) {
	if a.source == nil {
		return detection.ModelResult{}, fmt.Errorf("model_source_missing")
	}
	model, err := a.source()
	if err != nil {
		return detection.ModelResult{}, err
	}
	limited, ok := model.(interface {
		GenerateLimited(context.Context, string, string, string, int) (modelprovider.Result, error)
	})
	if !ok {
		return a.Generate(ctx, profileID, system, input)
	}
	result, err := limited.GenerateLimited(ctx, profileID, system, input, maxOutputTokens)
	if err != nil {
		return detection.ModelResult{}, err
	}
	return detection.ModelResult{
		Text: result.Text, ModelName: profileID,
		InputTokens: result.InputTokens, OutputTokens: result.OutputTokens,
	}, nil
}

// experimentFindingStore tags new findings with the resolved experiment before
// persistence. First attribution wins: a finding that already carries an
// experiment (or one merged from a prior observation) is never relabeled.
type experimentFindingStore struct {
	detection.Store
	experimentID string
	arm          string
}

func (s experimentFindingStore) UpsertFinding(ctx context.Context, finding detection.Finding) (detection.Finding, error) {
	if finding.ExperimentID == "" {
		finding.ExperimentID = s.experimentID
	}
	if finding.Arm == "" {
		finding.Arm = s.arm
	}
	return s.Store.UpsertFinding(ctx, finding)
}

// UpsertCampaignForFinding keeps the optional campaign recorder reachable
// through the wrapper; embedding alone would hide it from the engine's type
// assertion and silently stop cross-session correlation.
func (s experimentFindingStore) UpsertCampaignForFinding(ctx context.Context, orgID string, finding detection.Finding) error {
	recorder, ok := s.Store.(detection.CampaignRecorder)
	if !ok {
		return nil
	}
	if finding.ExperimentID == "" {
		finding.ExperimentID = s.experimentID
	}
	if finding.Arm == "" {
		finding.Arm = s.arm
	}
	return recorder.UpsertCampaignForFinding(ctx, orgID, finding)
}

// rolloutStore is the optional storage capability used to select the active
// experiment and resolve its most specific rollout for one session.
type rolloutStore interface {
	ListActiveExperiments(context.Context, string, time.Time) ([]string, error)
	ResolveEffectiveRollout(context.Context, string, string, detection.RolloutScope, time.Time) (detection.Rollout, bool, error)
}

// ResolveSessionRollout selects the first active experiment (newest
// effective_from, then experiment_id) that has an effective rollout for this
// session and resolves its arm. A store without rollout support, a storage
// error, or no active experiment keeps the current primary behavior and leaves
// the experiment fields empty.
func (r *Runner) ResolveSessionRollout(ctx context.Context, orgID string, scope detection.RolloutScope, nativeSessionID string) detection.RolloutDecision {
	now := r.now()
	defaultDecision := detection.ResolveArm(detection.ResolveInput{
		OrganizationID: orgID, NativeSessionID: nativeSessionID, Now: now,
	})
	store, ok := r.Store.(rolloutStore)
	if !ok || strings.TrimSpace(orgID) == "" {
		return defaultDecision
	}
	experiments, err := store.ListActiveExperiments(ctx, orgID, now)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("读取活动检测实验失败，保持 primary 行为", "organization_id", orgID, "error", err)
		}
		return defaultDecision
	}
	rollout, experimentID, found, err := detection.SelectExperimentRollout(experiments,
		func(experimentID string) (detection.Rollout, bool, error) {
			experimentScope := scope
			// session_bucket scope values use the stable 0-99 bucket, which
			// depends on the experiment id, so it is computed per experiment.
			experimentScope.SessionBucket = strconv.Itoa(detection.StableBucket(orgID, nativeSessionID, experimentID))
			return store.ResolveEffectiveRollout(ctx, orgID, experimentID, experimentScope, now)
		})
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("解析检测实验 rollout 失败，保持 primary 行为", "organization_id", orgID, "error", err)
		}
		return defaultDecision
	}
	if !found {
		return defaultDecision
	}
	return detection.ResolveArm(detection.ResolveInput{
		OrganizationID: orgID, NativeSessionID: nativeSessionID,
		ExperimentID: experimentID, Rollout: &rollout, Now: now,
	})
}

// ApplyRolloutDecision projects the resolved arm onto a judgment. It only
// restricts execution: control and shadow never enforce, and a canary session
// outside its bucket keeps alerting but cannot block.
func ApplyRolloutDecision(item *Judgment, decision detection.RolloutDecision) {
	if item == nil || decision.Source != detection.DecisionSourceRollout {
		return
	}
	item.ExperimentID = decision.ExperimentID
	item.Arm = string(decision.Arm)
	item.AlertProjection = string(decision.AlertProjection)
	item.WouldBlock = decision.WouldBlock
	switch decision.Arm {
	case detection.ArmControlNoAlert, detection.ArmShadow:
		item.Shadow = true
		item.Enforceable = false
	case detection.ArmCanary:
		if !decision.WouldBlock {
			item.Enforceable = false
		}
	}
	if item.Shadow {
		item.Enforceable = false
	}
	item.AlertSuppressedReason = AlertSuppressedReason(*item)
}

// AlertSuppressedReason returns why this judgment must not project an alert.
// An empty reason means normal projection. Control never alerts; shadow is
// count-only unless explicitly off; canary and primary follow the projection
// gate.
func AlertSuppressedReason(item Judgment) string {
	if strings.TrimSpace(item.ExperimentID) == "" {
		return ""
	}
	projection := detection.AlertProjection(item.AlertProjection)
	switch detection.Arm(item.Arm) {
	case detection.ArmControlNoAlert:
		return "control_no_alert"
	case detection.ArmShadow:
		if projection == detection.AlertProjectionOff {
			return "alert_projection_off"
		}
		return ""
	case detection.ArmCanary, detection.ArmPrimary:
		switch projection {
		case detection.AlertProjectionOff:
			return "alert_projection_off"
		case detection.AlertProjectionCountOnly:
			return "alert_projection_count_only"
		}
		return ""
	default:
		return "experiment_arm_invalid"
	}
}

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
	if budget := planBudget(plan); budget > 0 {
		if reader, ok := r.Store.(interface {
			SessionJudgmentTokens(context.Context, string, string) (int, error)
		}); ok {
			used, budgetErr := reader.SessionJudgmentTokens(ctx, job.OrganizationID, job.SessionID)
			if budgetErr == nil && used >= budget {
				return Judgment{}, errSessionTokenBudget
			}
		}
	}
	events, err := r.detectionEvents(ctx, job)
	if err != nil {
		return Judgment{}, err
	}
	analyzerConfig := analyzerConfigForPolicy(r.Config.DataPolicy, r.Config.ContentSources, r.Config.MaxInputTokens, r.Config.ProfileID)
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
	result, err := engine.AnalyzeSession(ctx, job.OrganizationID, job.SessionID, job.EventID, events, string(job.TriggerKind))
	if err != nil {
		return Judgment{}, err
	}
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
			ModelProfile: r.Config.ProfileID, CreatedAt: now, UpdatedAt: now,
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

// detectionJudgment projects a semantic detection result onto the existing
// judgment shape. Shadow is derived from the job and plan; a session job in
// shadow mode never enters the execution path.
func (r *Runner) detectionJudgment(result detection.SessionResult, job Job, alert runtime.Alert, plan detection.Plan, rollout detection.RolloutDecision) Judgment {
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
	shadow := job.Shadow || r.Config.Shadow
	if job.AlertID == "" && job.TriggerKind == TriggerSessionEvent {
		shadow = r.Config.Shadow || plan.Mode != "primary"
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
		if result.Coverage.State != detection.CoverageComplete || hasReviewFinding(result.Findings) {
			judgment.Verdict = VerdictUndetermined
			judgment.Status = StatusUndetermined
			judgment.Rationale = "检测覆盖不完整，不能判定为安全"
			if result.Coverage.State == detection.CoverageComplete {
				judgment.Rationale = "语义检测保留了需人工复核的结论，不能判定为安全"
			}
			judgment.Confidence = 0.3
			judgment.RecommendedAction = "review"
			judgment.MissingContext = allMissingContext(result.Findings, result.Coverage)
		} else {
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
// explicit judgment. It never runs a second model call: the event is recorded
// as a coverage gap and the asynchronous deep pass still analyzes the session.
func (r *Runner) syncSemanticFailure(alert runtime.Alert, eventID, policyVersion string, shadow bool, rollout detection.RolloutDecision, err error) Judgment {
	now := r.now()
	code := "sync_semantic_failed"
	switch {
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
// snapshot, and falls back to the legacy path on any analyzer failure.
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
	plan := r.PlanForProduct(alert.Scope.AgentProduct)
	profileID := strings.TrimSpace(r.Config.SyncProfileID)
	if profileID == "" {
		profileID = r.Config.ProfileID
	}
	analyzerConfig := analyzerConfigForPolicy(r.Config.DataPolicy, r.Config.ContentSources, r.Config.MaxInputTokens, profileID)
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
		return r.syncSemanticFailure(alert, eventID, policyVersion, shadow, rollout, err), true
	}
	result.PersistenceSkipped = persistenceSkipped
	job := Job{OrganizationID: alert.OrganizationID, AlertID: alert.ID, EventID: eventID,
		SessionID: sessionID, TriggerKind: TriggerPolicyDecision, PolicyVersion: policyVersion, Shadow: shadow}
	judgment := r.detectionJudgment(result, job, alert, plan, rollout)
	if !result.Analyzed {
		judgment.Status = StatusSkipped
		judgment.Verdict = VerdictUndetermined
		judgment.ErrorCode = "risk_gate_skipped"
		judgment.Rationale = "同步快速语义检测跳过本次事件"
	}
	return judgment, true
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
