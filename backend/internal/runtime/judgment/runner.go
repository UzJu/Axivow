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
)

// Config controls one runner. ProfileID is optional: empty means the platform
// default profile, so an existing DeepSeek-v4-flash configuration is reused
// without creating a second model profile.
type Config struct {
	ProfileID      string
	DataPolicy     DataPolicy
	MaxEvents      int
	MaxInputTokens int
	Shadow         bool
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
	Store  Store
	Models ModelSource
	Config Config
	Logger *slog.Logger
	Now    func() time.Time
}

// sessionReader is the optional session lookup used by continuous
// adjudication. A job without an alert must resolve its session (endpoint,
// product, instance, OS user) before a context can be built.
type sessionReader interface {
	GetAgentSession(ctx context.Context, orgID, sessionID string) (runtime.Session, error)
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
		judgment.RuleID = alert.RuleID
		judgment.ControlPoint = alert.ControlPoint
	}
	judgment.EndpointID = alert.Scope.EndpointID
	events, err := r.Store.SessionEvents(ctx, job.OrganizationID, job.SessionID)
	if err != nil {
		return r.saveFailure(ctx, job, judgment, "context_unavailable", err)
	}
	judgment = r.Evaluate(ctx, alert, events, job.EventID, job.TriggerKind, job.PolicyVersion, job.Shadow || r.Config.Shadow)
	if err := r.Store.SaveJudgment(ctx, job, judgment); err != nil {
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

// Evaluate builds the context packet and calls the configured model. It never
// writes to the database, so both the forked worker and the synchronous RPC
// share exactly the same validation and merge semantics.
func (r *Runner) Evaluate(ctx context.Context, alert runtime.Alert, events []runtime.StoredEvent, eventID string, trigger TriggerKind, policyVersion string, shadow bool) Judgment {
	now := r.now()
	judgment := Judgment{
		OrganizationID: alert.OrganizationID,
		AlertID:        alert.ID,
		EventID:        eventID,
		SessionID:      alert.Scope.RuntimeSessionID,
		EndpointID:     alert.Scope.EndpointID,
		RuleID:         alert.RuleID,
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
	bundle, err := BuildContext(alert, events, eventID, ContextOptions{
		DataPolicy:     r.Config.DataPolicy,
		MaxEvents:      r.Config.MaxEvents,
		MaxInputTokens: r.Config.MaxInputTokens,
	})
	if err != nil {
		return failJudgment(judgment, "context_unavailable")
	}
	judgment.ContextHash = bundle.Hash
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
	judgment.Categories = parsed.Categories
	judgment.Evidence = parsed.Evidence
	judgment.Rationale = parsed.Rationale
	judgment.RecommendedAction = parsed.RecommendedAction
	judgment.UpdatedAt = r.now()
	return judgment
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
