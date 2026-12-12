package judgment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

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
		MaxInputTokens: r.modelInputBudget(r.Config.ProfileID),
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
	var result modelprovider.Result
	var callErr error
	if queued, ok := model.(modelprovider.QueuedGenerator); ok {
		// Asynchronous judgments wait for profile capacity; a busy profile is
		// not a permanent judgment failure.
		result, callErr = queued.GenerateQueued(ctx, profileID, SystemPrompt(), string(bundle.JSON), 0, modelprovider.WorkloadJudgment)
	} else {
		result, callErr = model.Generate(ctx, profileID, SystemPrompt(), string(bundle.JSON))
	}
	judgment.LatencyMS = time.Since(started).Milliseconds()
	judgment.InputTokens = result.InputTokens
	judgment.OutputTokens = result.OutputTokens
	if callErr != nil {
		return failJudgment(judgment, modelErrorCode(callErr))
	}
	parsed, err := ParseOutput(result.Text, bundle)
	if err != nil {
		if r.Logger != nil {
			// Never log model output text: it can quote prompts, tool results or
			// credentials. Length and a digest are enough to correlate a repeat
			// with the upstream response.
			sum := sha256.Sum256([]byte(result.Text))
			r.Logger.Warn("研判模型输出不可解析", "error", err, "length", len(result.Text),
				"sha256_prefix", hex.EncodeToString(sum[:8]))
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
	// Asynchronous channel: the customer-facing async shadow switch governs
	// alert publication; the blocking shadow belongs to the synchronous path.
	return r.EvaluateBundle(ctx, alert, bundle, job.EventID, job.TriggerKind, job.PolicyVersion, job.Shadow || r.Config.ShadowEnabled), nil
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
