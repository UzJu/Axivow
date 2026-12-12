package judgment

import (
	"context"
	"encoding/json"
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
	// FailureMode is the organization's synchronous failure policy: "closed"
	// turns a failed sync judgment at a verified control point into an
	// enforceable deny (see ApplyFailureClosed). The Agent's local failure
	// matrix covers the unreachable-backend case independently.
	FailureMode string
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
	// EconomyProfileID is a deployment-level model profile used when the
	// rolling session budget is exhausted. Empty means degrade on the primary
	// profile and stop at the hard limit.
	EconomyProfileID string
	// IncrementalDisabled is the deployment rollback switch. It is wired from
	// runtime_judgment.incremental_disabled in Task 6.
	IncrementalDisabled bool
	// AsyncEnabled and ShadowEnabled are the two customer-facing runtime
	// protection switches. The case pipeline reads them per batch; the legacy
	// judgment worker keeps using AsyncEnabled only for enqueueing.
	AsyncEnabled  bool
	ShadowEnabled bool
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
	c.MaxInputTokens = s.MaxInputTokens
	c.Shadow = s.Shadow
	// The case pipeline derives its own shadow route from ShadowEnabled. A
	// disabled async pipeline keeps the preference for a later enable.
	c.AsyncEnabled = s.AsyncEnabled
	c.ShadowEnabled = s.ShadowEnabled
	c.SyncEnabled = s.Enabled
	c.MinConfidence = s.MinConfidence
	c.FailureMode = s.FailureMode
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
	// orgSettingsLoaded reports that Config was overlaid from the
	// organization's saved settings. Only then is AsyncEnabled authoritative;
	// a runner on deployment defaults (settings read failed or no settings
	// store) must not skip jobs just because the flag's zero value is false.
	orgSettingsLoaded bool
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
	clone.orgSettingsLoaded = true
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
	// This is the asynchronous outbox path: judgments, including semantic
	// detection calls made on their behalf, wait for profile capacity instead
	// of failing fast. The synchronous gRPC judge calls Evaluate directly and
	// keeps its fail-fast contract.
	ctx = modelprovider.WithWorkload(ctx, modelprovider.WorkloadJudgment)
	now := r.now()
	judgment := Judgment{
		OrganizationID: job.OrganizationID,
		AlertID:        job.AlertID,
		EventID:        job.EventID,
		SessionID:      job.SessionID,
		TriggerKind:    job.TriggerKind,
		PolicyVersion:  job.PolicyVersion,
		// Failures and budget skips persist before any plan is resolved, so the
		// judgment must at least carry the channel's async shadow switch. The
		// success paths derive the plan-aware shadow separately.
		Shadow:         job.Shadow || r.Config.ShadowEnabled,
		Status:         StatusUndetermined,
		Verdict:        VerdictUndetermined,
		PromptVersion:  PromptVersion,
		ContextVersion: ContextVersion,
		ModelProfile:   r.Config.ProfileID,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	// Disabling the asynchronous pipeline must stop automatic detection
	// immediately, including jobs enqueued before the switch was turned off.
	// An explicit manual re-judge (policy_decision) is an administrator action
	// and still runs.
	if r.orgSettingsLoaded && !r.Config.AsyncEnabled && job.TriggerKind != TriggerPolicyDecision {
		return r.saveSkipped(ctx, job, judgment, "async_disabled", errors.New("async detection disabled"))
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
		// The triggering event's native name is the only control point the
		// Agent actually reports for ordinary events. Backfill it here so a
		// newly created AI alert is not persisted with an empty control_point;
		// an event that carries control_point (AxivowPolicyDecision) wins.
		alert.ControlPoint = r.triggerEventControlPoint(ctx, job, session.ID)
	} else {
		alert, err = r.Store.GetAlert(ctx, job.OrganizationID, job.AlertID)
		if err != nil {
			return r.saveFailure(ctx, job, judgment, "alert_unavailable", err)
		}
	}
	// Failure and skip paths persist this judgment as-is; set the resolved
	// control point before any branch can save it. A missing triggering event
	// leaves it empty rather than guessing.
	judgment.ControlPoint = alert.ControlPoint
	judgment.EndpointID = alert.Scope.EndpointID
	// Once the product is known, the failure and skip paths get the same
	// plan-aware async shadow as successful judgments. Without this, a staged
	// shadow plan would still persist non-shadow failure rows.
	judgment.Shadow = detectionShadow(r.Config.ShadowEnabled, job, r.EffectiveAsyncPolicyForProduct(alert.Scope.AgentProduct).Plan())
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
		judgment = r.Evaluate(ctx, alert, events, job.EventID, job.TriggerKind, job.PolicyVersion, job.Shadow || r.Config.ShadowEnabled)
		ApplyRolloutDecision(&judgment, rollout)
	}
	// The asynchronous worker never answers the Agent: strip enforcement here so
	// the persisted execution view cannot claim a block that no endpoint applied.
	judgment = AsyncJudgmentNeverEnforces(judgment)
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

// triggerEventControlPoint resolves the control point of a continuous session
// judgment from the event that triggered it. Ordinary Agent events carry only
// native_event_name; an Axivow decision event may also carry a normalized
// control_point, which wins. A read failure or a missing event leaves the value
// empty instead of inventing a control point.
func (r *Runner) triggerEventControlPoint(ctx context.Context, job Job, sessionID string) string {
	eventID := strings.TrimSpace(job.EventID)
	if eventID == "" {
		return ""
	}
	reader, ok := r.Store.(sessionEventReader)
	if !ok {
		return ""
	}
	event, err := reader.SessionEvent(ctx, job.OrganizationID, sessionID, eventID)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Debug("读取触发事件失败，控制点保持未上报",
				"organization_id", job.OrganizationID,
				"session_id", sessionID, "event_id", eventID, "error", err)
		}
		return ""
	}
	return controlPointForEvent(event)
}

// controlPointForEvent is bounded to 128 runes; native event names and
// normalized values are untrusted adapter output.
func controlPointForEvent(event runtime.StoredEvent) string {
	controlPoint := ""
	if len(event.Normalized) > 0 {
		var fields struct {
			ControlPoint string `json:"control_point"`
		}
		if err := json.Unmarshal(event.Normalized, &fields); err == nil {
			controlPoint = strings.TrimSpace(fields.ControlPoint)
		}
	}
	if controlPoint == "" {
		controlPoint = strings.TrimSpace(event.NativeEventName)
	}
	if runes := []rune(controlPoint); len(runes) > 128 {
		controlPoint = string(runes[:128])
	}
	return controlPoint
}
