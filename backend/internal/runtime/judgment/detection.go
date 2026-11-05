package judgment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

// evaluateDetection runs the AI semantic full-chain analyzer for one session
// event. Findings are the primary result; the Judgment row is the bounded
// projection used by the existing agent/alert pipeline.
func (r *Runner) evaluateDetection(ctx context.Context, job Job, alert runtime.Alert) (Judgment, error) {
	detectionStore, ok := r.Store.(detection.Store)
	if !ok {
		return Judgment{}, fmt.Errorf("研判存储不支持检测结论持久化")
	}
	if budget := planBudget(r.Config.DetectionPlan); budget > 0 {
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
	plan := r.Config.DetectionPlan
	if plan.Mode == "" {
		plan = detection.DefaultPlan()
	}
	analyzerConfig := detection.DefaultAnalyzerConfig()
	analyzerConfig.ProfileID = r.Config.ProfileID
	if r.Config.DataPolicy != DataPolicyRedactedExcerpt {
		analyzerConfig.AllowPrompt = false
		analyzerConfig.AllowToolInput = false
		analyzerConfig.AllowToolResult = false
	}
	if r.Config.ContentSources != (ContentSources{}) {
		analyzerConfig.AllowPrompt = r.Config.ContentSources.UserPrompt == "bounded"
		analyzerConfig.AllowToolInput = r.Config.ContentSources.ToolInput == "bounded"
		analyzerConfig.AllowToolResult = r.Config.ContentSources.ToolResult == "bounded"
	}
	if r.Config.MaxInputTokens > 0 {
		analyzerConfig.MaxInputTokens = r.Config.MaxInputTokens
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
		return Judgment{
			OrganizationID: job.OrganizationID, AlertID: job.AlertID, EventID: job.EventID,
			SessionID: job.SessionID, EndpointID: alert.Scope.EndpointID,
			ControlPoint: alert.ControlPoint, PolicyVersion: job.PolicyVersion,
			TriggerKind: job.TriggerKind, Status: StatusSkipped, Verdict: VerdictUndetermined,
			Rationale: "检测计划跳过本次事件：" + reason, ErrorCode: reason,
			Shadow:        job.Shadow || r.Config.Shadow || plan.Mode != "primary",
			PromptVersion: detection.PromptVersion, ContextVersion: detection.ContextVersion,
			ModelProfile: r.Config.ProfileID, CreatedAt: now, UpdatedAt: now,
		}, nil
	}
	return r.detectionJudgment(result, job, alert, plan), nil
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

func coverageJSONFor(result detection.SessionResult) []byte {
	raw, _ := json.Marshal(map[string]any{
		"schema_version": "coverage-3", "scope": "semantic_facts",
		"coverage": result.Coverage, "facts": result.Facts,
		"graph_nodes": result.GraphNodes, "graph_edges": result.GraphEdges,
		"flow_signals": result.FlowSignals, "pass": result.Pass,
		"findings": len(result.Findings), "skipped_gate": true,
	})
	return raw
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
func (r *Runner) detectionJudgment(result detection.SessionResult, job Job, alert runtime.Alert, plan detection.Plan) Judgment {
	now := r.now()
	judgment := Judgment{
		OrganizationID: job.OrganizationID, AlertID: job.AlertID, EventID: job.EventID,
		SessionID: job.SessionID, EndpointID: alert.Scope.EndpointID,
		ControlPoint: alert.ControlPoint, PolicyVersion: job.PolicyVersion,
		TriggerKind: job.TriggerKind, CreatedAt: now, UpdatedAt: now,
		PromptVersion: detection.PromptVersion, ContextVersion: detection.ContextVersion,
		ModelProfile: r.Config.ProfileID, ModelName: result.ModelName,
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
		if result.Coverage.State != detection.CoverageComplete {
			judgment.Verdict = VerdictUndetermined
			judgment.Status = StatusUndetermined
			judgment.Rationale = "检测覆盖不完整，不能判定为安全"
			judgment.Confidence = 0.3
			judgment.RecommendedAction = "review"
			judgment.MissingContext = allMissingContext(result.Findings, result.Coverage)
		} else {
			judgment.Verdict = VerdictBenign
			judgment.Status = StatusSucceeded
			judgment.Confidence = 0.7
			judgment.Rationale = "AI 全链路语义检测未发现风险"
			judgment.RecommendedAction = "allow"
		}
		judgment.RiskScore = 0
	}
	coverageJSON, _ := json.Marshal(map[string]any{
		"schema_version": "coverage-3",
		"scope":          "semantic_facts",
		"coverage":       result.Coverage,
		"facts":          result.Facts,
		"graph_nodes":    result.GraphNodes,
		"graph_edges":    result.GraphEdges,
		"flow_signals":   result.FlowSignals,
		"pass":           result.Pass,
		"findings":       len(result.Findings),
		"skipped_gate":   result.SkippedByGate,
	})
	judgment.ContextCoverage = coverageJSON
	effective := DeriveEffective(judgment, r.Config.MinConfidence, r.Config.SyncEnabled, judgment.Shadow)
	judgment.EffectiveAction = string(effective.Action)
	judgment.Enforceable = effective.Enforceable
	judgment.SemanticsVersion = effective.SemanticsVersion
	return judgment
}

// EvaluateSemantic runs the fast semantic pass for the synchronous gRPC path.
// It uses the request's bounded event window, never waits for a database
// snapshot, and falls back to the legacy path on any analyzer failure.
func (r *Runner) EvaluateSemantic(ctx context.Context, alert runtime.Alert, events []runtime.StoredEvent, eventID, policyVersion string, shadow bool) (Judgment, bool) {
	if !r.Config.SemanticDetectionEnabled || len(events) == 0 {
		return Judgment{}, false
	}
	plan := r.Config.DetectionPlan
	if plan.Mode == "" {
		plan = detection.DefaultPlan()
	}
	analyzerConfig := detection.DefaultAnalyzerConfig()
	analyzerConfig.ProfileID = r.Config.ProfileID
	if r.Config.DataPolicy != DataPolicyRedactedExcerpt {
		analyzerConfig.AllowPrompt = false
		analyzerConfig.AllowToolInput = false
		analyzerConfig.AllowToolResult = false
	}
	if r.Config.ContentSources != (ContentSources{}) {
		analyzerConfig.AllowPrompt = r.Config.ContentSources.UserPrompt == "bounded"
		analyzerConfig.AllowToolInput = r.Config.ContentSources.ToolInput == "bounded"
		analyzerConfig.AllowToolResult = r.Config.ContentSources.ToolResult == "bounded"
	}
	engine := &detection.Engine{
		Analyzer: &detection.Analyzer{
			Models: func() (detection.Model, error) { return detectionModelAdapter{source: r.Models}, nil },
			Config: analyzerConfig, Logger: r.Logger,
		},
		Plan: plan, Logger: r.Logger, Now: r.Now,
	}
	sessionID := alert.Scope.RuntimeSessionID
	result, err := engine.AnalyzeSession(ctx, alert.OrganizationID, sessionID, eventID, events, string(TriggerPolicyDecision))
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("同步语义检测失败，回退 legacy", "event_id", eventID, "error", err)
		}
		return Judgment{}, false
	}
	job := Job{OrganizationID: alert.OrganizationID, AlertID: alert.ID, EventID: eventID,
		SessionID: sessionID, TriggerKind: TriggerPolicyDecision, PolicyVersion: policyVersion, Shadow: shadow}
	judgment := r.detectionJudgment(result, job, alert, plan)
	if !result.Analyzed {
		judgment.Status = StatusSkipped
		judgment.Verdict = VerdictUndetermined
		judgment.ErrorCode = "risk_gate_skipped"
		judgment.Rationale = "同步快速语义检测跳过本次事件"
	}
	return judgment, true
}
