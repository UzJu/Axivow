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

// saveSkipped records a budget-limited judgment as skipped rather than failed.
// The job is still completed, but callers can distinguish a context budget
// decision from a storage/model failure.
func (r *Runner) saveSkipped(ctx context.Context, job Job, judgment Judgment, code string, cause error) (bool, error) {
	judgment.Status = StatusSkipped
	judgment.Verdict = VerdictUndetermined
	judgment.ErrorCode = code
	judgment.Rationale = skipRationale(cause)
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
func skipRationale(cause error) string {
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
