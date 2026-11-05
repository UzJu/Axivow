package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

const (
	defaultAuditIntegrityInterval = 5 * time.Minute
	// defaultAuditIntegrityWindow bounds each verification to the newest N
	// entries. Verifying the whole table on every tick would grow with retention
	// and turn a cheap integrity check into a full scan.
	defaultAuditIntegrityWindow = int64(5000)
)

// AuditIntegrityStore 是审计完整性巡检的持久化端口。ListAuditOrganizations
// 必须返回有审计链头的组织；Verification 只读，不写账本。
type AuditIntegrityStore interface {
	ListAuditOrganizations(ctx context.Context) ([]string, error)
	AuditChainHead(ctx context.Context, orgID string) (audit.ChainHead, error)
	VerifyAuditChain(ctx context.Context, orgID string, fromSeq, toSeq int64) (audit.Verification, error)
}

// AuditIntegrityRecorder 接收每次巡检的内存状态。生产环境使用
// audit.IntegrityMonitor；测试可注入记录器。
type AuditIntegrityRecorder interface {
	RecordCheck(at time.Time, organizations int, checkedEntries int64, failures []audit.IntegrityFailure)
}

// AuditIntegrityWorker 定期验证每个组织审计链的最近 N 条。它只读账本：
// 校验失败时记录 ERROR 日志并更新内存状态，不向损坏链追加事件，避免制造
// 更多无法解释的记录。
type AuditIntegrityWorker struct {
	logger   *slog.Logger
	store    AuditIntegrityStore
	recorder AuditIntegrityRecorder
	interval time.Duration
	window   int64
	now      func() time.Time
}

// NewAuditIntegrityWorker 构造巡检 Worker。interval <= 0 时使用默认 5 分钟。
func NewAuditIntegrityWorker(logger *slog.Logger, store AuditIntegrityStore,
	recorder AuditIntegrityRecorder, interval time.Duration) *AuditIntegrityWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = defaultAuditIntegrityInterval
	}
	return &AuditIntegrityWorker{
		logger:   logger,
		store:    store,
		recorder: recorder,
		interval: interval,
		window:   defaultAuditIntegrityWindow,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// WithWindow 修改每次校验的最近条目数；<=0 恢复默认值。仅用于配置与测试。
func (w *AuditIntegrityWorker) WithWindow(window int64) *AuditIntegrityWorker {
	if window > 0 {
		w.window = window
	}
	return w
}

// WithClock 注入测试时钟。生产装配不调用它。
func (w *AuditIntegrityWorker) WithClock(now func() time.Time) *AuditIntegrityWorker {
	if now != nil {
		w.now = now
	}
	return w
}

// Run 启动时巡检一次，然后按 interval 重复，直到 ctx 取消。
func (w *AuditIntegrityWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := w.ProcessOnce(ctx); err != nil && ctx.Err() == nil {
			w.logger.Warn("审计完整性巡检失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// ProcessOnce 巡检一次所有组织。单组织失败不会中断其余组织；只有列出组织
// 失败才返回 error。无论成功与否都会更新内存状态。
func (w *AuditIntegrityWorker) ProcessOnce(ctx context.Context) (int, error) {
	if ctx.Err() != nil {
		return 0, nil
	}
	now := w.now().UTC()
	orgs, err := w.store.ListAuditOrganizations(ctx)
	if err != nil {
		failures := []audit.IntegrityFailure{{Reason: "organizations_unavailable"}}
		w.record(now, 0, 0, failures)
		w.logger.Error("审计完整性巡检无法列出组织", "error", err)
		return 0, err
	}

	failures := make([]audit.IntegrityFailure, 0)
	var checkedEntries int64
	for _, orgID := range orgs {
		if ctx.Err() != nil {
			break
		}
		head, err := w.store.AuditChainHead(ctx, orgID)
		if err != nil {
			failures = append(failures, audit.IntegrityFailure{
				OrganizationID: orgID, Reason: "chain_head_unavailable",
			})
			w.logger.Error("审计完整性巡检读取链头失败",
				"organization_id", orgID, "error", err)
			continue
		}
		fromSeq := head.NextSeq - w.window
		if fromSeq < 1 {
			fromSeq = 1
		}
		verification, err := w.store.VerifyAuditChain(ctx, orgID, fromSeq, 0)
		if err != nil {
			failures = append(failures, audit.IntegrityFailure{
				OrganizationID: orgID, Reason: "verify_failed",
			})
			w.logger.Error("审计完整性巡检校验出错",
				"organization_id", orgID, "from_seq", fromSeq, "error", err)
			continue
		}
		checkedEntries += int64(verification.Checked)
		if !verification.OK {
			failures = append(failures, audit.IntegrityFailure{
				OrganizationID: orgID,
				Seq:            verification.FailureSeq,
				Reason:         verification.Reason,
			})
			w.logger.Error("审计链完整性校验失败",
				"organization_id", orgID,
				"from_seq", fromSeq,
				"failure_seq", verification.FailureSeq,
				"reason", verification.Reason)
		}
	}
	if ctx.Err() != nil {
		// A cancelled shutdown leaves a partial sweep; recording it as "ok" or
		// "failed" would misstate what was actually verified.
		return 0, nil
	}
	w.record(now, len(orgs), checkedEntries, failures)
	return len(orgs), nil
}

func (w *AuditIntegrityWorker) record(at time.Time, organizations int, checkedEntries int64, failures []audit.IntegrityFailure) {
	if w.recorder != nil {
		w.recorder.RecordCheck(at, organizations, checkedEntries, failures)
	}
}
