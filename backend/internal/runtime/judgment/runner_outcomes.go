package judgment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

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

// budgetSkipCoalesceWindow bounds how often a budget-stopped session records
// the same skip. One row per window keeps the paused state visible without
// writing an "undetermined / not analyzed" judgment for every event.
const budgetSkipCoalesceWindow = 15 * time.Minute

// sessionJudgmentLister is implemented by the PostgreSQL store. Fakes without
// it simply keep the per-event skip row.
type sessionJudgmentLister interface {
	ListBySession(context.Context, string, string, int) ([]Judgment, SessionJudgmentSummary, error)
}

// judgmentJobCompleter marks a claimed job succeeded without inserting a
// judgment row. Only repeated budget skips take this path.
type judgmentJobCompleter interface {
	CompleteJudgmentJobWithoutResult(context.Context, Job) error
}

// repeatedBudgetSkip reports whether the newest judgment for this session is
// already the same hard-budget skip. The budget window is one hour; a stopped
// session otherwise writes one skip per event and floods the history.
func (r *Runner) repeatedBudgetSkip(ctx context.Context, job Job) bool {
	lister, ok := r.Store.(sessionJudgmentLister)
	if !ok || job.SessionID == "" {
		return false
	}
	items, _, err := lister.ListBySession(ctx, job.OrganizationID, job.SessionID, 1)
	if err != nil || len(items) == 0 {
		return false
	}
	latest := items[0]
	if latest.Status != StatusSkipped || latest.ErrorCode != "session_token_budget" {
		return false
	}
	return r.now().Sub(latest.CreatedAt) < budgetSkipCoalesceWindow
}

// saveSkipped records a budget-limited judgment as skipped rather than failed.
// The job is still completed, but callers can distinguish a context budget
// decision from a storage/model failure.
func (r *Runner) saveSkipped(ctx context.Context, job Job, judgment Judgment, code string, cause error) (bool, error) {
	// The hard cap is a session state, not a per-event conclusion. Coalesce
	// repeated skips so the console does not show dozens of "undetermined /
	// not analyzed" rows for one paused hour.
	if code == "session_token_budget" && r.repeatedBudgetSkip(ctx, job) {
		if completer, ok := r.Store.(judgmentJobCompleter); ok {
			if err := completer.CompleteJudgmentJobWithoutResult(ctx, job); err != nil {
				return true, err
			}
			return true, nil
		}
	}
	judgment.Status = StatusSkipped
	judgment.Verdict = VerdictUndetermined
	judgment.ErrorCode = code
	judgment.Rationale = skipRationale(code, cause)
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

// skipRationale never claims the model saw something it did not.
func skipRationale(code string, cause error) string {
	if code == "async_disabled" {
		return "异步检测已关闭，本次未执行研判"
	}
	var budget *sessionBudgetError
	if errors.As(cause, &budget) {
		return fmt.Sprintf(
			"会话 AI 研判预算已达硬上限（窗口内已用 %d / 硬上限 %d tokens），本次未研判；窗口结束后自动恢复",
			budget.Used, budget.HardLimit)
	}
	return "研判上下文超出预算，已跳过"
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
