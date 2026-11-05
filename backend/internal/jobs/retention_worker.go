package jobs

import (
	"context"
	"log/slog"
	"time"
)

// RetentionStore deletes runtime data whose retention window has elapsed.
type RetentionStore interface {
	DeleteExpiredRuntime(context.Context, time.Time) (int64, error)
}

// RetentionWorker periodically purges expired runtime rows. The default policy
// is 90 days, applied by the migration; organizations can shorten it later via
// the same retention_until column.
type RetentionWorker struct {
	logger   *slog.Logger
	store    RetentionStore
	interval time.Duration
}

func NewRetentionWorker(logger *slog.Logger, store RetentionStore, interval time.Duration) *RetentionWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = time.Hour
	}
	return &RetentionWorker{logger: logger, store: store, interval: interval}
}

func (w *RetentionWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			n, err := w.store.DeleteExpiredRuntime(ctx, time.Now().UTC())
			if err != nil {
				w.logger.Warn("运行时数据清理失败", "error", err)
				continue
			}
			if n > 0 {
				w.logger.Info("运行时数据清理完成", "deleted", n)
			}
		}
	}
}
