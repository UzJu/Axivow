package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

const defaultAuditRetentionInterval = 24 * time.Hour

// AuditRetentionStore is the persistence port for audit retention pruning.
// CreateAuditCheckpoint must succeed before PruneAuditEvents is called; the
// worker never deletes without a signed checkpoint.
type AuditRetentionStore interface {
	AuditOrganizationsBefore(ctx context.Context, cutoff time.Time) ([]string, error)
	CreateAuditCheckpoint(ctx context.Context, orgID string) (audit.Checkpoint, error)
	PruneAuditEvents(ctx context.Context, orgID string, cutoff time.Time, checkpointSeq int64) (audit.PruneResult, error)
}

// AuditRetentionWorker periodically deletes fully expired, non-held audit
// events. retentionDays 0 or a deployment-wide legal hold disables deletion.
// Because audit_events is hash-partitioned by organization, the worker deletes
// a contiguous seq prefix through the store's controlled maintenance path; it
// never drops a partition.
type AuditRetentionWorker struct {
	logger        *slog.Logger
	store         AuditRetentionStore
	retentionDays int
	globalHold    bool
	interval      time.Duration
	now           func() time.Time
}

func NewAuditRetentionWorker(logger *slog.Logger, store AuditRetentionStore,
	retentionDays int, globalHold bool, interval time.Duration) *AuditRetentionWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = defaultAuditRetentionInterval
	}
	return &AuditRetentionWorker{
		logger:        logger,
		store:         store,
		retentionDays: retentionDays,
		globalHold:    globalHold,
		interval:      interval,
		now:           func() time.Time { return time.Now().UTC() },
	}
}

// WithClock injects a test clock. Production wiring does not call it.
func (w *AuditRetentionWorker) WithClock(now func() time.Time) *AuditRetentionWorker {
	if now != nil {
		w.now = now
	}
	return w
}

// Run prunes once at startup and then once per interval until ctx is cancelled.
func (w *AuditRetentionWorker) Run(ctx context.Context) error {
	if w.retentionDays <= 0 {
		w.logger.Info("audit.retention_days=0，审计保留清理未启用（只导出不删除）")
		<-ctx.Done()
		return nil
	}
	if w.globalHold {
		w.logger.Info("audit.legal_hold=true，审计保留清理被全局法律保留阻止")
		<-ctx.Done()
		return nil
	}
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := w.ProcessOnce(ctx); err != nil {
			w.logger.Warn("审计保留清理失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// ProcessOnce prunes every organization with expired rows. It returns the
// number of deleted rows. Per-organization errors are logged and do not stop
// the sweep; the error return only carries a failure to list organizations.
func (w *AuditRetentionWorker) ProcessOnce(ctx context.Context) (int64, error) {
	if ctx.Err() != nil || w.retentionDays <= 0 || w.globalHold {
		return 0, nil
	}
	cutoff := w.now().Add(-time.Duration(w.retentionDays) * 24 * time.Hour)
	orgs, err := w.store.AuditOrganizationsBefore(ctx, cutoff)
	if err != nil {
		return 0, err
	}
	var deleted int64
	for _, orgID := range orgs {
		if ctx.Err() != nil {
			break
		}
		// A signed checkpoint is a precondition: retention must never remove the
		// only evidence that the chain existed at that point.
		checkpoint, err := w.store.CreateAuditCheckpoint(ctx, orgID)
		if err != nil {
			w.logger.Warn("保留清理前创建审计 checkpoint 失败，跳过该组织",
				"organization_id", orgID, "error", err)
			continue
		}
		result, err := w.store.PruneAuditEvents(ctx, orgID, cutoff, checkpoint.Seq)
		if err != nil {
			w.logger.Warn("审计保留清理失败", "organization_id", orgID, "error", err)
			continue
		}
		if result.Skipped {
			w.logger.Info("审计保留清理跳过", "organization_id", orgID, "reason", result.Reason)
			continue
		}
		deleted += result.DeletedCount
		w.logger.Info("审计保留清理完成",
			"organization_id", orgID,
			"deleted", result.DeletedCount,
			"pruned_through_seq", result.PrunedThrough,
			"checkpoint_seq", result.CheckpointSeq)
	}
	return deleted, nil
}
