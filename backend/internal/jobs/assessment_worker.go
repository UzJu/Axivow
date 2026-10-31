// Package jobs 实现 Backend 的异步任务消费者。
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// AssessmentWorker consumes queued assessment runs and executes the static
// detector against the immutable Skill archive. AI and sandbox detectors are
// not configured in this stage; a run that requests them ends as
// "inconclusive", never "completed/clean".
type AssessmentWorker struct {
	logger   *slog.Logger
	store    assessment.WorkerStore
	interval time.Duration
}

func NewAssessmentWorker(logger *slog.Logger, store assessment.WorkerStore, interval time.Duration) *AssessmentWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 3 * time.Second
	}
	return &AssessmentWorker{logger: logger, store: store, interval: interval}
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

	finalState, err := w.execute(ctx, run)
	if err != nil {
		w.logger.Warn("评估执行失败，标记 failed", "run", run.ID, "error", err)
		_ = w.store.UpdateRunState(ctx, run.ID, assessment.RunFailed)
		return true, nil
	}
	if err := w.store.UpdateRunState(ctx, run.ID, finalState); err != nil {
		return true, err
	}
	w.logger.Info("评估任务完成", "run", run.ID, "state", finalState)
	return true, nil
}

func (w *AssessmentWorker) execute(ctx context.Context, run assessment.Run) (assessment.RunState, error) {
	assetID, contentHash, _, err := w.store.AssetVersionRef(ctx, run.OrganizationID, run.AssetVersionID)
	if err != nil {
		return "", err
	}
	archive, err := w.store.SkillArchiveByHash(ctx, run.OrganizationID, contentHash)
	if errors.Is(err, assessment.ErrNotFound) {
		// 内容尚未上传：不能判定为安全。
		return assessment.RunInconclusive, nil
	}
	if err != nil {
		return "", err
	}

	findings, err := assessment.ScanArchive(contentHash, archive)
	if err != nil {
		return "", err
	}
	versionID := run.AssetVersionID
	for i := range findings {
		findings[i].OrganizationID = run.OrganizationID
		findings[i].AssessmentRunID = run.ID
		findings[i].AssetID = assetID
		findings[i].AssetVersionID = &versionID
	}
	if err := w.store.InsertFindings(ctx, run.ID, findings); err != nil {
		return "", err
	}

	// 首阶段未配置 AI/沙箱检测：请求了这些检测器时明确 inconclusive。
	for _, d := range run.Detectors {
		if d == "ai" || d == "sandbox" {
			return assessment.RunInconclusive, nil
		}
	}
	return assessment.RunCompleted, nil
}
