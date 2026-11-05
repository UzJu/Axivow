// Package jobs 实现 Backend 的异步任务消费者。
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// AssessmentWorker consumes queued assessment runs and executes the static
// detector against the immutable Skill archive. AI and sandbox detectors are
// not configured in this stage; a run that requests them ends as
// "inconclusive", never "completed/clean".
type AssessmentWorker struct {
	logger   *slog.Logger
	store    assessment.WorkerStore
	models   ModelSnapshot
	sandbox  sandbox.Evaluator
	audit    assessment.AuditWriter
	interval time.Duration
	// timeout 是单次快速阶段执行的上限；大 Skill 的多块 AI 调用可能持续
	// 数十分钟，由部署配置传入，默认 12 分钟。
	timeout time.Duration
}

const defaultAssessmentWorkerTimeout = 12 * time.Minute

// DefaultAssessmentTimeout 是部署未配置 task_timeout_seconds 时的单次执行预算。
// 装配层用它推导快速阶段领取窗口（租约必须不小于执行超时）。
const DefaultAssessmentTimeout = defaultAssessmentWorkerTimeout

func NewAssessmentWorker(logger *slog.Logger, store assessment.WorkerStore, interval time.Duration) *AssessmentWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 3 * time.Second
	}
	return &AssessmentWorker{logger: logger, store: store, interval: interval, timeout: defaultAssessmentWorkerTimeout}
}

// Run processes runs until ctx is cancelled.
func (w *AssessmentWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			for {
				processed, err := w.ProcessOne(ctx)
				if err != nil {
					w.logger.Warn("评估任务执行失败", "error", err)
					break
				}
				if !processed {
					break
				}
			}
		}
	}
}

// ProcessOne claims and executes at most one queued run. It returns false when
// no run was queued.
func (w *AssessmentWorker) ProcessOne(ctx context.Context) (bool, error) {
	run, err := w.store.ClaimNextRun(ctx)
	if errors.Is(err, assessment.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	taskCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	if store, ok := w.store.(interface {
		AssessmentCancelled(context.Context, string, string, int) (bool, error)
	}); ok {
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-taskCtx.Done():
					return
				case <-ticker.C:
					cancelled, err := store.AssessmentCancelled(taskCtx, run.OrganizationID, run.ID, run.Attempt)
					if err != nil || cancelled {
						cancel()
						return
					}
				}
			}
		}()
	}
	findings, finalState, details, sandboxTask, err := w.evaluate(taskCtx, run)
	if err != nil {
		finalState = assessment.RunFailed
		sandboxTask = nil
		details["error"] = "assessment_execution_failed"
	}
	// Persist under a fresh bounded context so cancellation/timeout still records
	// the terminal outcome; stale attempts are fenced by the database.
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer finishCancel()
	if store, ok := w.store.(assessment.FastStageStore); ok {
		// findings、阶段状态与 sandbox_tasks 任务必须同事务提交，避免崩溃后
		// 留下等待沙箱却没有任务的 run。
		created, err := store.CompleteFastStage(finishCtx, run, findings, finalState, details, sandboxTask)
		if err != nil {
			return true, err
		}
		if created && sandboxTask != nil {
			assessment.WriteSandboxEnqueueAudit(finishCtx, w.logger, w.audit, run.OrganizationID,
				assessment.SystemAuditActor, run.ID, sandboxTask.Origin, sandboxTask.TriggerMode,
				sandboxTask.PolicyRevision, "fast_stage")
		}
	} else if store, ok := w.store.(AssessmentCompletionStore); ok {
		if sandboxTask != nil {
			w.logger.Warn("存储不支持快速阶段，沙箱任务未创建", "run", run.ID)
		}
		if err := store.CompleteAssessment(finishCtx, run, findings, finalState, details); err != nil {
			return true, err
		}
	} else {
		if sandboxTask != nil {
			w.logger.Warn("存储不支持快速阶段，沙箱任务未创建", "run", run.ID)
		}
		if err := w.store.InsertFindings(finishCtx, run.ID, findings); err != nil {
			return true, err
		}
		if err := w.store.UpdateRunState(finishCtx, run.ID, finalState); err != nil {
			return true, err
		}
	}
	w.logger.Info("评估任务完成", "run", run.ID, "state", finalState)
	return true, nil
}

func (w *AssessmentWorker) execute(ctx context.Context, run assessment.Run) (assessment.RunState, error) {
	findings, state, _, _, err := w.evaluate(ctx, run)
	if err != nil {
		return "", err
	}
	if err := w.store.InsertFindings(ctx, run.ID, findings); err != nil {
		return "", err
	}
	return state, nil
}
func (w *AssessmentWorker) WithSandbox(e sandbox.Evaluator) *AssessmentWorker {
	w.sandbox = e
	return w
}

// WithAudit enables best-effort audit writes for sandbox tasks enqueued by the
// fast stage. A nil writer keeps audit disabled.
func (w *AssessmentWorker) WithAudit(audit assessment.AuditWriter) *AssessmentWorker {
	w.audit = audit
	return w
}

// WithTimeout sets the per-run execution budget. Values <= 0 keep the default.
func (w *AssessmentWorker) WithTimeout(timeout time.Duration) *AssessmentWorker {
	if timeout > 0 {
		w.timeout = timeout
	}
	return w
}
