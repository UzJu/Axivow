package judgment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// Config controls one runner. ProfileID is optional: empty means the platform
// default profile, so an existing DeepSeek-v4-flash configuration is reused
// without creating a second model profile.
type Config struct {
	ProfileID string
	// SyncProfileID selects the model for the synchronous semantic pass.
	// Empty reuses ProfileID.
	SyncProfileID  string
	DataPolicy     DataPolicy
	ContextProfile string
	ContentSources ContentSources
	MaxEvents      int
	MaxInputTokens int
	Shadow         bool
	// SyncEnabled and MinConfidence are used to derive the enforceability of a
	// synchronous judgment. The worker keeps them at their zero values.
	SyncEnabled   bool
	MinConfidence float64
	// SessionMemoryEnabled routes both continuous and alert jobs through the
	// bounded session memory snapshot instead of loading the full SessionEvents
	// window. The snapshot still includes the triggering event and alert scope.
	SessionMemoryEnabled bool
	// RecentWindowEvents caps history projections from the memory snapshot.
	RecentWindowEvents int
	// RelevanceLimit is reserved for memory relevance ranking. Fixed keys and
	// intent are never dropped to satisfy it.
	RelevanceLimit int
	// SessionMemoryMaxInputTokens bounds the memory context packet. Zero means
	// the assemble default (12000 tokens from configuration).
	SessionMemoryMaxInputTokens int
	// SemanticDetectionEnabled routes session jobs through the AI semantic
	// full-chain detection engine instead of the legacy event-window verdict.
	SemanticDetectionEnabled bool
	// DetectionPlan controls fast/deep, gating, coverage and budgets.
	DetectionPlan detection.Plan
	// DetectionProductPlans overrides DetectionPlan per agent product. A
	// matching product snapshot replaces the base plan entirely.
	DetectionProductPlans map[string]detection.Plan
}

// withSettings overlays organization-owned values on a deployment default.
func (c Config) withSettings(s Settings) Config {
	c.ProfileID = s.ProfileID
	c.SyncProfileID = s.SyncProfileID
	if s.DataPolicy == string(DataPolicyRedactedExcerpt) || s.DataPolicy == string(DataPolicyMetadataOnly) {
		c.DataPolicy = DataPolicy(s.DataPolicy)
	}
	if s.ContextProfile != "" {
		c.ContextProfile = s.ContextProfile
	}
	if s.ContentSources != (ContentSources{}) {
		c.ContentSources = s.ContentSources
	}
	if s.MaxEvents > 0 {
		c.MaxEvents = s.MaxEvents
	}
	if s.MaxInputTokens > 0 {
		c.MaxInputTokens = s.MaxInputTokens
	}
	c.Shadow = s.Shadow
	c.SyncEnabled = s.Enabled
	c.MinConfidence = s.MinConfidence
	c.SessionMemoryEnabled = s.SessionMemory.Enabled
	if s.SessionMemory.RecentWindowEvents > 0 {
		c.RecentWindowEvents = s.SessionMemory.RecentWindowEvents
	}
	if s.SessionMemory.RelevanceLimit > 0 {
		c.RelevanceLimit = s.SessionMemory.RelevanceLimit
	}
	if s.SessionMemory.MaxInputTokens > 0 {
		c.SessionMemoryMaxInputTokens = s.SessionMemory.MaxInputTokens
	}
	c.SemanticDetectionEnabled = s.SemanticDetectionEnabled
	if s.DetectionPlan.Mode != "" {
		c.DetectionPlan = s.DetectionPlan
	}
	c.DetectionProductPlans = s.DetectionProductPlans
	return c
}

// Model is the bounded model invocation surface. *modelprovider.Service
// implements it; tests provide a deterministic fake.
type Model interface {
	Generate(ctx context.Context, profileID, system, input string) (modelprovider.Result, error)
}

// ModelSource resolves the currently configured model on each job so a
// configuration revision takes effect without restarting the worker.
type ModelSource func() (Model, error)

// Runner evaluates a bounded context packet and, in worker mode, persists the
// result. The same evaluation path is used by the synchronous gRPC judge.
type Runner struct {
	Store           Store
	Models          ModelSource
	EmbeddingSource EmbeddingSource
	Config          Config
	Logger          *slog.Logger
	Now             func() time.Time
}

// sessionReader is the optional session lookup used by continuous
// adjudication. A job without an alert must resolve its session (endpoint,
// product, instance, OS user) before a context can be built.
type sessionReader interface {
	GetAgentSession(ctx context.Context, orgID, sessionID string) (runtime.Session, error)
}

// sessionMemoryReader and sessionEventReader are optional capabilities of the
// judgment store. The memory path requires both; a store that cannot provide
// them fails explicitly instead of falling back to a full SessionEvents scan.
type sessionMemoryReader interface {
	SessionMemorySnapshot(ctx context.Context, orgID, sessionID string) (memory.Snapshot, error)
}

type sessionMemoryLimitReader interface {
	SessionMemorySnapshotLimit(ctx context.Context, orgID, sessionID string, limit int) (memory.Snapshot, error)
}

type sessionMemoryRelevantReader interface {
	SessionMemoryRelevant(ctx context.Context, orgID, sessionID string, before time.Time, beforeSequence int64,
		toolName, pathDir, urlHost, commandDigest, searchText string, limit int) ([]memory.Projection, error)
}

type sessionEventReader interface {
	SessionEvent(ctx context.Context, orgID, sessionID, eventID string) (runtime.StoredEvent, error)
}

// sessionMemorySummaryReader is an optional capability of the judgment store.
// A missing capability or a read failure only marks the summary unavailable in
// coverage; it never blocks the judgment. The summary is a model-generated
// index, not evidence, so the sync/alert paths do not depend on it.
type sessionMemorySummaryReader interface {
	SessionMemorySummary(ctx context.Context, orgID, sessionID string) (memory.SummarySnapshot, error)
}

// ProcessOne claims at most one job. It returns false when the queue is empty.
// Execution failures are persisted as a failed judgment (never as benign) and
// do not abort the worker loop. Status=undetermined stays reserved for a model
// that ran successfully but could not reach a conclusion.
func (r *Runner) ProcessOne(ctx context.Context) (bool, error) {
	job, err := r.Store.ClaimJob(ctx)
	if errors.Is(err, ErrNoJob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return r.processClaimed(ctx, job)
}

// ForOrganization returns a runner configured by the organization's saved
// runtime settings. The synchronous gRPC judge uses this so a console change
// applies to pre-action judgment without a process restart.
func (r *Runner) ForOrganization(ctx context.Context, orgID string) *Runner {
	reader, ok := r.Store.(interface {
		GetJudgmentSettings(context.Context, string) (Settings, error)
	})
	if !ok {
		return r
	}
	settings, err := reader.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("读取组织研判配置失败，使用部署默认值", "organization_id", orgID, "error", err)
		}
		return r
	}
	clone := *r
	clone.Config = r.Config.withSettings(settings)
	return &clone
}

func (r *Runner) processClaimed(ctx context.Context, job Job) (bool, error) {
	effective := r.ForOrganization(ctx, job.OrganizationID)
	if effective != r {
		return effective.processClaimedWithSettings(ctx, job)
	}
	return r.processClaimedWithSettings(ctx, job)
}

func (r *Runner) processClaimedWithSettings(ctx context.Context, job Job) (bool, error) {
	now := r.now()
	judgment := Judgment{
		OrganizationID: job.OrganizationID,
		AlertID:        job.AlertID,
		EventID:        job.EventID,
		SessionID:      job.SessionID,
		TriggerKind:    job.TriggerKind,
		PolicyVersion:  job.PolicyVersion,
		Shadow:         job.Shadow,
		Status:         StatusUndetermined,
		Verdict:        VerdictUndetermined,
		PromptVersion:  PromptVersion,
		ContextVersion: ContextVersion,
		ModelProfile:   r.Config.ProfileID,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if strings.TrimSpace(job.SessionID) == "" {
		return r.saveFailure(ctx, job, judgment, "session_unavailable", nil)
	}
	var alert runtime.Alert
	var err error
	if strings.TrimSpace(job.AlertID) == "" {
		// Continuous session adjudication: there is no alert or rule signal.
		// Build a synthetic scope from the stored session; it only feeds the
		// context packet and the judgment row and never creates or updates an
		// alert.
		session, err := r.session(ctx, job)
		if err != nil {
			return r.saveFailure(ctx, job, judgment, "session_unavailable", err)
		}
		alert = alertForSession(job, session)
	} else {
		alert, err = r.Store.GetAlert(ctx, job.OrganizationID, job.AlertID)
		if err != nil {
			return r.saveFailure(ctx, job, judgment, "alert_unavailable", err)
		}
		judgment.ControlPoint = alert.ControlPoint
	}
	judgment.EndpointID = alert.Scope.EndpointID
	nativeSessionID := strings.TrimSpace(alert.Scope.SessionID)
	if nativeSessionID == "" {
		// Fall back to the internal id only when the native session is absent;
		// it still keeps one session in one arm across events.
		nativeSessionID = strings.TrimSpace(job.SessionID)
	}
	rollout := r.ResolveSessionRollout(ctx, job.OrganizationID, detection.RolloutScope{
		AgentProduct: alert.Scope.AgentProduct,
		EndpointID:   alert.Scope.EndpointID,
	}, nativeSessionID)
	if r.Config.SemanticDetectionEnabled {
		evaluated, evalErr := r.evaluateDetection(ctx, job, alert, rollout)
		if errors.Is(evalErr, errSessionTokenBudget) {
			return r.saveSkipped(ctx, job, judgment, "session_token_budget", evalErr)
		}
		if evalErr != nil {
			return r.saveFailure(ctx, job, judgment, "semantic_detection_failed", evalErr)
		}
		judgment = evaluated
	} else if r.Config.SessionMemoryEnabled {
		// Continuous session jobs use the bounded memory snapshot. On any
		// failure the job is recorded as context_unavailable; it never falls
		// back to loading the full session window (that would silently restore
		// the O(N²) path the memory snapshot exists to avoid).
		evaluated, err := r.evaluateSessionMemory(ctx, alert, job)
		if err != nil {
			if errors.Is(err, ErrMemoryContextBudgetExceeded) {
				return r.saveSkipped(ctx, job, judgment, "budget_exceeded", err)
			}
			return r.saveFailure(ctx, job, judgment, "context_unavailable", err)
		}
		judgment = evaluated
		ApplyRolloutDecision(&judgment, rollout)
	} else {
		events, err := r.Store.SessionEvents(ctx, job.OrganizationID, job.SessionID)
		if err != nil {
			return r.saveFailure(ctx, job, judgment, "context_unavailable", err)
		}
		judgment = r.Evaluate(ctx, alert, events, job.EventID, job.TriggerKind, job.PolicyVersion, job.Shadow || r.Config.Shadow)
		ApplyRolloutDecision(&judgment, rollout)
	}
	if err := r.Store.SaveJudgment(ctx, job, judgment); err != nil {
		// Do not leave the claimed job in running forever after a persistence
		// failure; mark it failed so it is visible and can be requeued manually.
		if failErr := r.Store.FailJob(ctx, job, "save_failed"); failErr != nil && r.Logger != nil {
			r.Logger.Warn("标记研判任务失败状态失败", "job", job.ID, "error", failErr)
		}
		return true, fmt.Errorf("保存研判结果: %w", err)
	}
	if r.Logger != nil {
		r.Logger.Info("研判任务完成",
			"judgment", judgment.ID, "alert", job.AlertID, "trigger", job.TriggerKind,
			"verdict", judgment.Verdict, "status", judgment.Status,
			"latency_ms", judgment.LatencyMS, "error", judgment.ErrorCode)
	}
	return true, nil
}

// session resolves the internal session row for a continuous job.
func (r *Runner) session(ctx context.Context, job Job) (runtime.Session, error) {
	reader, ok := r.Store.(sessionReader)
	if !ok {
		return runtime.Session{}, errors.New("研判存储不支持读取会话")
	}
	return reader.GetAgentSession(ctx, job.OrganizationID, job.SessionID)
}

// alertForSession builds the synthetic, alert-free scope used by continuous
// adjudication. Rule and control-point fields stay empty; the context builder
// falls back to the triggering event's own native name.
func alertForSession(job Job, session runtime.Session) runtime.Alert {
	return runtime.Alert{
		OrganizationID: job.OrganizationID,
		PolicyVersion:  job.PolicyVersion,
		Scope: runtime.AlertScope{
			EndpointID:       session.EndpointID,
			SessionID:        session.NativeSessionID,
			RuntimeSessionID: session.ID,
			AgentProduct:     session.AgentProduct,
			AgentInstanceID:  session.AgentInstanceID,
			OSUserID:         session.OSUserID,
		},
	}
}

// Evaluate builds the context packet from the event window and calls the
// configured model. It never writes to the database, so both the forked worker
// and the synchronous RPC share exactly the same validation and merge
// semantics. The alert path keeps the legacy event-window behavior.
func (r *Runner) Evaluate(ctx context.Context, alert runtime.Alert, events []runtime.StoredEvent, eventID string, trigger TriggerKind, policyVersion string, shadow bool) Judgment {
	judgment := r.baseJudgment(alert, eventID, trigger, policyVersion, shadow)
	bundle, err := BuildContext(alert, events, eventID, ContextOptions{
		DataPolicy:     r.Config.DataPolicy,
		Sources:        r.Config.ContentSources,
		MaxEvents:      r.Config.MaxEvents,
		MaxInputTokens: r.Config.MaxInputTokens,
	})
	if err != nil {
		return failJudgment(judgment, "context_unavailable")
	}
	return r.evaluateBundle(ctx, judgment, bundle)
}

// EvaluateBundle calls the configured model with an already-built context
// packet. The memory path uses it to pass the snapshot-derived bundle while
// sharing the exact same validation, evidence checks and merge semantics as the
// event-window path. Coverage is persisted on the judgment.
func (r *Runner) EvaluateBundle(ctx context.Context, alert runtime.Alert, bundle ContextBundle, eventID string, trigger TriggerKind, policyVersion string, shadow bool) Judgment {
	return r.evaluateBundle(ctx, r.baseJudgment(alert, eventID, trigger, policyVersion, shadow), bundle)
}

func (r *Runner) baseJudgment(alert runtime.Alert, eventID string, trigger TriggerKind, policyVersion string, shadow bool) Judgment {
	now := r.now()
	return Judgment{
		OrganizationID: alert.OrganizationID,
		AlertID:        alert.ID,
		EventID:        eventID,
		SessionID:      alert.Scope.RuntimeSessionID,
		EndpointID:     alert.Scope.EndpointID,
		ControlPoint:   alert.ControlPoint,
		TriggerKind:    trigger,
		PolicyVersion:  policyVersion,
		Shadow:         shadow,
		Status:         StatusUndetermined,
		Verdict:        VerdictUndetermined,
		PromptVersion:  PromptVersion,
		ContextVersion: ContextVersion,
		ModelProfile:   r.Config.ProfileID,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
}

func (r *Runner) evaluateBundle(ctx context.Context, judgment Judgment, bundle ContextBundle) Judgment {
	judgment.ContextHash = bundle.Hash
	judgment.ContextCoverage = bundle.Coverage
	if r.Models == nil {
		if r.Logger != nil {
			r.Logger.Warn("研判模型来源未配置")
		}
		return failJudgment(judgment, "model_unconfigured")
	}
	model, err := r.Models()
	if err != nil || model == nil {
		if r.Logger != nil {
			r.Logger.Warn("研判模型不可用", "error", err, "nil", model == nil)
		}
		return failJudgment(judgment, "model_unconfigured")
	}
	profileID := r.resolveProfileID(model)
	if profileID == "" {
		return failJudgment(judgment, "model_unconfigured")
	}
	judgment.ModelProfile = profileID
	started := time.Now()
	result, callErr := model.Generate(ctx, profileID, SystemPrompt(), string(bundle.JSON))
	judgment.LatencyMS = time.Since(started).Milliseconds()
	judgment.InputTokens = result.InputTokens
	judgment.OutputTokens = result.OutputTokens
	if callErr != nil {
		return failJudgment(judgment, modelErrorCode(callErr))
	}
	parsed, err := ParseOutput(result.Text, bundle)
	if err != nil {
		if r.Logger != nil {
			prefix := result.Text
			if len(prefix) > 300 {
				prefix = prefix[:300]
			}
			r.Logger.Warn("研判模型输出不可解析", "error", err, "length", len(result.Text), "prefix", prefix)
		}
		return failJudgment(judgment, "invalid_model_output")
	}
	judgment.Status = parsed.Status
	judgment.Verdict = parsed.Verdict
	judgment.RiskScore = parsed.RiskScore
	judgment.Confidence = parsed.Confidence
	judgment.DetectionName = parsed.DetectionName
	judgment.Categories = parsed.Categories
	judgment.MissingContext = parsed.MissingContext
	judgment.Evidence = parsed.Evidence
	judgment.Rationale = parsed.Rationale
	judgment.RecommendedAction = parsed.RecommendedAction
	effective := DeriveEffective(judgment, r.Config.MinConfidence, r.Config.SyncEnabled, judgment.Shadow)
	judgment.EffectiveAction = string(effective.Action)
	judgment.Enforceable = effective.Enforceable
	judgment.SemanticsVersion = effective.SemanticsVersion
	judgment.UpdatedAt = r.now()
	return judgment
}

// evaluateSessionMemory builds a bounded context from the session memory
// snapshot and evaluates it. Both memory and single-event reads are optional
// store capabilities; a missing capability is an explicit failure, never a
// silent fallback to the full event window.
func (r *Runner) evaluateSessionMemory(ctx context.Context, alert runtime.Alert, job Job) (Judgment, error) {
	memoryReader, ok := r.Store.(sessionMemoryReader)
	if !ok {
		return Judgment{}, errors.New("研判存储不支持读取会话记忆")
	}
	eventReader, ok := r.Store.(sessionEventReader)
	if !ok {
		return Judgment{}, errors.New("研判存储不支持读取单条事件")
	}
	var snapshot memory.Snapshot
	var err error
	if limiter, ok := r.Store.(sessionMemoryLimitReader); ok {
		snapshot, err = limiter.SessionMemorySnapshotLimit(
			ctx, job.OrganizationID, job.SessionID, r.Config.RecentWindowEvents)
	} else {
		snapshot, err = memoryReader.SessionMemorySnapshot(ctx, job.OrganizationID, job.SessionID)
	}
	if err != nil {
		return Judgment{}, fmt.Errorf("读取会话记忆: %w", err)
	}
	current, err := eventReader.SessionEvent(ctx, job.OrganizationID, job.SessionID, job.EventID)
	if err != nil {
		return Judgment{}, fmt.Errorf("读取触发事件: %w", err)
	}
	// The summary is optional. A missing reader or a failed read is declared as
	// coverage and never blocks the judgment: the model still receives the
	// original bounded events. A summary that is present but unusable is
	// filtered in BuildContextFromMemory.
	if summaryReader, ok := r.Store.(sessionMemorySummaryReader); ok {
		summary, summaryErr := summaryReader.SessionMemorySummary(ctx, job.OrganizationID, job.SessionID)
		if summaryErr != nil {
			if r.Logger != nil {
				r.Logger.Warn("读取会话摘要失败", "job", job.ID, "error", summaryErr)
			}
			// A snapshot that already carried a summary stays usable; only an
			// absent summary is declared unavailable.
			if snapshot.Summary == nil {
				snapshot.Coverage.MissingFields = appendUnique(snapshot.Coverage.MissingFields, "memory_summary_unavailable")
			}
		} else {
			snapshot.Summary = &summary
		}
	}
	if relevantReader, ok := r.Store.(sessionMemoryRelevantReader); ok {
		relevant, relErr := r.relevantMemory(ctx, relevantReader, job, current)
		if relErr != nil {
			if r.Logger != nil {
				r.Logger.Warn("读取会话相关记忆失败", "job", job.ID, "error", relErr)
			}
			snapshot.Coverage.MissingFields = appendUnique(snapshot.Coverage.MissingFields, "memory_relevance_unavailable")
		} else {
			snapshot.Relevant = relevant
		}
	}
	bundle, err := BuildContextFromMemory(alert, current, snapshot, r.memoryContextOptions())
	if err != nil {
		return Judgment{}, err
	}
	return r.EvaluateBundle(ctx, alert, bundle, job.EventID, job.TriggerKind, job.PolicyVersion, job.Shadow || r.Config.Shadow), nil
}

// relevantMemory selects mid-session projections related to the current action.
func (r *Runner) relevantMemory(ctx context.Context, reader sessionMemoryRelevantReader, job Job, current runtime.StoredEvent) ([]memory.Projection, error) {
	source := memory.SourceEvent{
		EventID:         current.EventID,
		NativeEventName: current.NativeEventName,
		Normalized:      current.Normalized,
		ObservedAt:      current.ObservedAt,
		Sequence:        current.Sequence,
	}
	classification := memory.Classify(source)
	projection, _ := memory.ProjectEvent(source, classification)
	limit := r.Config.RelevanceLimit
	if limit <= 0 {
		limit = 20
	}
	return reader.SessionMemoryRelevant(ctx, job.OrganizationID, job.SessionID,
		current.ObservedAt, current.Sequence,
		projection.ToolName, projection.PathDir, projection.URLHost, projection.CommandDigest,
		projection.Excerpt, limit)
}

// memoryContextOptions uses the dedicated session-memory token budget so the
// memory path stays independent from the legacy event-window budget.
func (r *Runner) memoryContextOptions() ContextOptions {
	maxTokens := r.Config.SessionMemoryMaxInputTokens
	if maxTokens <= 0 {
		maxTokens = 12000
	}
	return ContextOptions{
		DataPolicy:         r.Config.DataPolicy,
		Sources:            r.Config.ContentSources,
		MaxEvents:          r.Config.MaxEvents,
		MaxInputTokens:     maxTokens,
		RecentWindowEvents: r.Config.RecentWindowEvents,
		RelevanceLimit:     r.Config.RelevanceLimit,
	}
}

// resolveProfileID uses the configured default profile. If the platform has
// exactly one profile but no default (a common local setup), it selects that
// profile instead of failing the whole judgment path.
func (r *Runner) resolveProfileID(model Model) string {
	if strings.TrimSpace(r.Config.ProfileID) != "" {
		return strings.TrimSpace(r.Config.ProfileID)
	}
	viewer, ok := model.(interface {
		View() modelprovider.ConfigurationView
	})
	if !ok {
		return ""
	}
	view := viewer.View()
	if view.DefaultProfile != "" {
		return view.DefaultProfile
	}
	if len(view.Profiles) == 1 {
		return view.Profiles[0].ID
	}
	if r.Logger != nil {
		r.Logger.Warn("研判模型配置没有默认 profile 且 profile 数不为 1", "profiles", len(view.Profiles))
	}
	return ""
}

func (r *Runner) saveFailure(ctx context.Context, job Job, judgment Judgment, code string, cause error) (bool, error) {
	judgment = failJudgment(judgment, code)
	if r.Logger != nil && cause != nil {
		r.Logger.Warn("研判任务失败", "job", job.ID, "code", code, "error", cause)
	}
	if err := r.Store.SaveJudgment(ctx, job, judgment); err != nil {
		if failErr := r.Store.FailJob(ctx, job, "save_failed"); failErr != nil && r.Logger != nil {
			r.Logger.Warn("标记研判任务失败状态失败", "job", job.ID, "error", failErr)
		}
		return true, err
	}
	return true, nil
}

// saveSkipped records a budget-limited judgment as skipped rather than failed.
// The job is still completed, but callers can distinguish a context budget
// decision from a storage/model failure.
func (r *Runner) saveSkipped(ctx context.Context, job Job, judgment Judgment, code string, cause error) (bool, error) {
	judgment.Status = StatusSkipped
	judgment.Verdict = VerdictUndetermined
	judgment.ErrorCode = code
	judgment.Rationale = "研判上下文超出预算，已跳过"
	judgment.UpdatedAt = r.now()
	if r.Logger != nil {
		r.Logger.Warn("研判任务跳过", "job", job.ID, "code", code, "error", cause)
	}
	if err := r.Store.SaveJudgment(ctx, job, judgment); err != nil {
		if failErr := r.Store.FailJob(ctx, job, "save_failed"); failErr != nil && r.Logger != nil {
			r.Logger.Warn("标记跳过的研判任务失败状态失败", "job", job.ID, "error", failErr)
		}
		return true, err
	}
	return true, nil
}

func failJudgment(judgment Judgment, code string) Judgment {
	// Failed marks an execution error (model unavailable, invalid output, ...).
	// The verdict remains undetermined because the model never produced a
	// usable conclusion; this keeps "failed" distinct from a model-reported
	// undetermined verdict.
	judgment.Status = StatusFailed
	judgment.Verdict = VerdictUndetermined
	judgment.ErrorCode = code
	judgment.Rationale = "研判未能完成：" + code
	judgment.UpdatedAt = time.Now().UTC()
	return judgment
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func modelErrorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "model_timeout"
	case errors.Is(err, context.Canceled):
		return "model_canceled"
	case errors.Is(err, modelprovider.ErrBusy):
		return "model_busy"
	case errors.Is(err, modelprovider.ErrNotConfigured):
		return "model_unconfigured"
	case errors.Is(err, modelprovider.ErrInvalidOutput), errors.Is(err, modelprovider.ErrOutputTruncated):
		return "invalid_model_output"
	case errors.Is(err, modelprovider.ErrUnavailable):
		return "model_unavailable"
	default:
		return "model_error"
	}
}
