package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

const (
	defaultAuditExportInterval = 5 * time.Second
	defaultAuditExportLease    = 5 * time.Minute
	// auditAsyncExportMaxRecords bounds one asynchronous export. It is larger
	// than the synchronous 10000-entry limit because the worker can page, but
	// still bounded so one job cannot exhaust disk or memory.
	auditAsyncExportMaxRecords = 100000
	auditExportPageSize        = 1000
	auditExportMaxAttempts     = 5
	auditExportErrorLimit      = 500
)

// AuditExportStore is the persistence port used by AuditExportWorker.
// Complete/Retry/Fail take the claim attempt as a lease token; implementations
// must ignore updates from a stale attempt whose lease was reclaimed.
type AuditExportStore interface {
	ClaimAuditExportJob(ctx context.Context, now time.Time, lease time.Duration) (audit.ExportJob, bool, error)
	ListAuditEvents(ctx context.Context, orgID string, filter audit.ListFilter) ([]audit.Entry, string, error)
	CompleteAuditExportJob(ctx context.Context, jobID string, attempt int,
		artifactPath, sha256Hex, signature, signaturePath, keyID string,
		recordCount int64, completedAt time.Time) error
	RetryAuditExportJob(ctx context.Context, jobID string, attempt int, message string, retryAt time.Time) error
	FailAuditExportJob(ctx context.Context, jobID string, attempt int, message string, completedAt time.Time) error
}

// AuditExportWorker claims pending audit export jobs and writes signed JSONL
// artifacts. The artifact format matches the synchronous export: one ledger
// entry per line, HTML escaping disabled. A .sig file stores the hex Ed25519
// signature over the SHA-256 digest bytes, and the same digest/signature/key_id
// are recorded on the job.
type AuditExportWorker struct {
	logger    *slog.Logger
	store     AuditExportStore
	signer    audit.Signer
	exportDir string
	interval  time.Duration
	lease     time.Duration
	now       func() time.Time
}

func NewAuditExportWorker(logger *slog.Logger, store AuditExportStore, signer audit.Signer,
	exportDir string, interval time.Duration) *AuditExportWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = defaultAuditExportInterval
	}
	return &AuditExportWorker{
		logger:    logger,
		store:     store,
		signer:    signer,
		exportDir: exportDir,
		interval:  interval,
		lease:     defaultAuditExportLease,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// WithClock injects a test clock. Production wiring does not call it.
func (w *AuditExportWorker) WithClock(now func() time.Time) *AuditExportWorker {
	if now != nil {
		w.now = now
	}
	return w
}

// Run processes jobs until ctx is cancelled.
func (w *AuditExportWorker) Run(ctx context.Context) error {
	if w.exportDir == "" {
		w.logger.Warn("audit.export_dir 未配置，异步审计导出 Worker 不启动")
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
			w.logger.Warn("审计导出任务处理失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// ProcessOnce claims and processes at most one job. It reports whether a job
// was claimed. A processing failure is returned after being recorded on the
// job (retry or terminal failure).
func (w *AuditExportWorker) ProcessOnce(ctx context.Context) (bool, error) {
	if ctx.Err() != nil {
		return false, nil
	}
	if w.signer == nil {
		return false, errors.New("审计签名器未配置，无法执行异步导出")
	}
	now := w.now()
	job, ok, err := w.store.ClaimAuditExportJob(ctx, now, w.lease)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	processErr := w.export(ctx, job)
	if processErr != nil {
		w.recordFailure(ctx, job, processErr, now)
		return true, processErr
	}
	return true, nil
}

func (w *AuditExportWorker) export(ctx context.Context, job audit.ExportJob) error {
	filter, err := auditListFilterFromMap(job.Filter)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(w.exportDir, job.OrgID), 0o700); err != nil {
		return fmt.Errorf("创建审计导出目录: %w", err)
	}
	finalPath := filepath.Join(w.exportDir, job.OrgID, job.ID+".jsonl")
	signaturePath := finalPath + ".sig"
	temp, err := os.CreateTemp(filepath.Dir(finalPath), ".audit-export-*.tmp")
	if err != nil {
		return fmt.Errorf("创建审计导出临时文件: %w", err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		temp.Close()
		os.Remove(tempPath)
	}

	hasher := sha256.New()
	encoder := json.NewEncoder(io.MultiWriter(temp, hasher))
	encoder.SetEscapeHTML(false)

	var total int64
	cursor := ""
	for {
		page := filter
		page.Cursor = cursor
		page.Limit = auditExportPageSize
		entries, next, err := w.store.ListAuditEvents(ctx, job.OrgID, page)
		if err != nil {
			cleanup()
			return fmt.Errorf("读取审计账本: %w", err)
		}
		for _, entry := range entries {
			if err := encoder.Encode(entry); err != nil {
				cleanup()
				return fmt.Errorf("生成审计导出: %w", err)
			}
			total++
			if total > auditAsyncExportMaxRecords {
				cleanup()
				return fmt.Errorf("导出范围超过异步上限 %d 条", auditAsyncExportMaxRecords)
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("刷新审计导出文件: %w", err)
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempPath)
		return fmt.Errorf("关闭审计导出文件: %w", err)
	}

	digest := hasher.Sum(nil)
	digestHex := hex.EncodeToString(digest)
	signature := w.signer.Sign(digest)
	if len(signature) == 0 {
		os.Remove(tempPath)
		return errors.New("审计签名器返回空签名")
	}
	signatureHex := hex.EncodeToString(signature)
	if err := os.WriteFile(signaturePath+".tmp", []byte(signatureHex+"\n"), 0o600); err != nil {
		os.Remove(tempPath)
		return fmt.Errorf("写入审计导出签名: %w", err)
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		os.Remove(tempPath)
		os.Remove(signaturePath + ".tmp")
		return fmt.Errorf("发布审计导出文件: %w", err)
	}
	if err := os.Rename(signaturePath+".tmp", signaturePath); err != nil {
		os.Remove(signaturePath + ".tmp")
		return fmt.Errorf("发布审计导出签名: %w", err)
	}

	if err := w.store.CompleteAuditExportJob(ctx, job.ID, job.Attempts, finalPath,
		digestHex, signatureHex, signaturePath, w.signer.KeyID(), total, w.now()); err != nil {
		return err
	}
	w.logger.Info("审计导出任务完成", "job_id", job.ID, "organization_id", job.OrgID,
		"records", total, "sha256", digestHex, "key_id", w.signer.KeyID())
	return nil
}

func (w *AuditExportWorker) recordFailure(ctx context.Context, job audit.ExportJob, cause error, now time.Time) {
	message := truncateAuditError(cause.Error())
	if job.Attempts >= auditExportMaxAttempts {
		if err := w.store.FailAuditExportJob(ctx, job.ID, job.Attempts, message, now); err != nil && ctx.Err() == nil {
			w.logger.Warn("标记审计导出任务失败出错", "job_id", job.ID, "error", err)
		}
		return
	}
	retryAt := now.Add(auditExportBackoff(job.Attempts))
	if err := w.store.RetryAuditExportJob(ctx, job.ID, job.Attempts, message, retryAt); err != nil && ctx.Err() == nil {
		w.logger.Warn("重试审计导出任务出错", "job_id", job.ID, "error", err)
	}
}

// auditExportBackoff grows from one minute to a one-hour ceiling.
func auditExportBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	backoff := time.Minute << (attempt - 1)
	if backoff > time.Hour || backoff <= 0 {
		return time.Hour
	}
	return backoff
}

func truncateAuditError(message string) string {
	if len(message) <= auditExportErrorLimit {
		return message
	}
	return message[:auditExportErrorLimit]
}

// auditListFilterFromMap rebuilds a ListFilter from the stored job envelope.
// Numeric JSON values decode as float64; integral values are required.
func auditListFilterFromMap(values map[string]any) (audit.ListFilter, error) {
	filter := audit.ListFilter{}
	stringField := func(key string) string {
		if value, ok := values[key].(string); ok {
			return strings.TrimSpace(value)
		}
		return ""
	}
	filter.Action = stringField("action")
	filter.TargetType = stringField("target_type")
	filter.TargetID = stringField("target_id")
	filter.RequestID = stringField("request_id")
	filter.CommandID = stringField("command_id")
	filter.ApprovalID = stringField("approval_id")
	filter.ChainID = stringField("chain_id")
	filter.Outcome = stringField("outcome")
	intField := func(key string) (int64, error) {
		switch value := values[key].(type) {
		case nil:
			return 0, nil
		case float64:
			if value < 0 || value != float64(int64(value)) {
				return 0, fmt.Errorf("%s 需要非负整数", key)
			}
			return int64(value), nil
		case string:
			parsed, err := strconv.ParseInt(value, 10, 64)
			if err != nil || parsed < 0 {
				return 0, fmt.Errorf("%s 需要非负整数", key)
			}
			return parsed, nil
		default:
			return 0, fmt.Errorf("%s 需要非负整数", key)
		}
	}
	var err error
	if filter.FromSeq, err = intField("from_seq"); err != nil {
		return filter, err
	}
	if filter.ToSeq, err = intField("to_seq"); err != nil {
		return filter, err
	}
	timeField := func(key string) (*time.Time, error) {
		raw := stringField(key)
		if raw == "" {
			return nil, nil
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, fmt.Errorf("%s 需要 RFC 3339 时间", key)
		}
		return &parsed, nil
	}
	if filter.Since, err = timeField("since"); err != nil {
		return filter, err
	}
	if filter.Until, err = timeField("until"); err != nil {
		return filter, err
	}
	if filter.Since != nil && filter.Until != nil && !filter.Until.After(*filter.Since) {
		return filter, errors.New("until 必须晚于 since")
	}
	if filter.FromSeq > 0 && filter.ToSeq > 0 && filter.ToSeq < filter.FromSeq {
		return filter, errors.New("to_seq 不能小于 from_seq")
	}
	return filter, nil
}
