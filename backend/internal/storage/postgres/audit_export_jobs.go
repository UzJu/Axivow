package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// ErrAuditExportJobNotFound reports an unknown export job id for the
// organization (including a malformed UUID).
var ErrAuditExportJobNotFound = audit.ErrExportJobNotFound

const auditExportJobColumns = `id, organization_id, status, filter, format,
	requested_by, artifact_path, artifact_sha256, signature, signature_path,
	key_id, error, created_at, started_at, completed_at, attempts,
	next_attempt_at, lease_until`

// encodeAuditExportEnvelope stores the caller filter plus the record count in
// the filter jsonb column, matching the synchronous export layout.
func encodeAuditExportEnvelope(filter map[string]any, recordCount int64) ([]byte, error) {
	if filter == nil {
		filter = map[string]any{}
	}
	raw, err := json.Marshal(map[string]any{
		"filter":       filter,
		"record_count": recordCount,
	})
	if err != nil {
		return nil, fmt.Errorf("序列化审计导出过滤条件: %w", err)
	}
	return raw, nil
}

// decodeAuditExportEnvelope accepts both the {filter, record_count} envelope
// and a bare filter object (defensive for rows written by older builds).
func decodeAuditExportEnvelope(raw []byte) (map[string]any, int64, error) {
	if len(raw) == 0 {
		return map[string]any{}, 0, nil
	}
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, 0, fmt.Errorf("解析审计导出过滤条件: %w", err)
	}
	filter := envelope
	count := int64(0)
	if inner, ok := envelope["filter"].(map[string]any); ok {
		filter = inner
		if value, ok := envelope["record_count"].(float64); ok {
			count = int64(value)
		}
	}
	if filter == nil {
		filter = map[string]any{}
	}
	return filter, count, nil
}

// CreateAuditExportJob inserts a pending asynchronous export request. The job
// carries only the filter envelope; audit content is produced later by the
// worker and never stored in the job row.
func (s *Store) CreateAuditExportJob(ctx context.Context, orgID string, job audit.ExportJob) (audit.ExportJob, error) {
	if orgID == "" {
		return audit.ExportJob{}, errors.New("审计导出任务缺少组织")
	}
	status := job.Status
	if status == "" {
		status = audit.ExportJobPending
	}
	format := job.Format
	if format == "" {
		format = "jsonl"
	}
	envelope, err := encodeAuditExportEnvelope(job.Filter, job.RecordCount)
	if err != nil {
		return audit.ExportJob{}, err
	}
	created, err := scanAuditExportJob(s.pool.QueryRow(ctx, `
INSERT INTO audit_export_jobs
  (organization_id, status, filter, format, requested_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+auditExportJobColumns, orgID, status, envelope, format, job.RequestedBy))
	if err != nil {
		return audit.ExportJob{}, fmt.Errorf("创建审计导出任务: %w", err)
	}
	return created, nil
}

// GetAuditExportJob returns one job scoped to the organization. Malformed ids
// are reported as not found instead of a database type error.
func (s *Store) GetAuditExportJob(ctx context.Context, orgID, jobID string) (audit.ExportJob, error) {
	if orgID == "" || jobID == "" {
		return audit.ExportJob{}, ErrAuditExportJobNotFound
	}
	job, err := scanAuditExportJob(s.pool.QueryRow(ctx, `
SELECT `+auditExportJobColumns+` FROM audit_export_jobs
WHERE organization_id = $1 AND id = $2`, orgID, jobID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return audit.ExportJob{}, ErrAuditExportJobNotFound
	}
	if err != nil {
		return audit.ExportJob{}, err
	}
	return job, nil
}

// ClaimAuditExportJob leases one pending/retry request using SKIP LOCKED so
// concurrent workers never process the same job. The returned Attempts value is
// the lease token callers must pass to Complete/Retry/Fail: a worker whose lease
// expired and was reclaimed cannot overwrite the newer attempt.
func (s *Store) ClaimAuditExportJob(ctx context.Context, now time.Time, lease time.Duration) (audit.ExportJob, bool, error) {
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	leaseUntil := now.Add(lease)
	var jobID string
	err := s.pool.QueryRow(ctx, `
WITH candidate AS (
    SELECT id FROM audit_export_jobs
    WHERE status IN ('pending', 'retry')
      AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
      AND (lease_until IS NULL OR lease_until <= $1)
    ORDER BY created_at ASC
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE audit_export_jobs j
SET status = 'running',
    attempts = j.attempts + 1,
    started_at = COALESCE(j.started_at, $1),
    lease_until = $2,
    updated_at = $1
FROM candidate
WHERE j.id = candidate.id
RETURNING j.id`, now, leaseUntil).Scan(&jobID)
	if errors.Is(err, pgx.ErrNoRows) {
		return audit.ExportJob{}, false, nil
	}
	if err != nil {
		return audit.ExportJob{}, false, fmt.Errorf("领取审计导出任务: %w", err)
	}
	job, err := scanAuditExportJob(s.pool.QueryRow(ctx, `
SELECT `+auditExportJobColumns+` FROM audit_export_jobs WHERE id = $1`, jobID))
	if err != nil {
		return audit.ExportJob{}, false, fmt.Errorf("读取已领取的审计导出任务: %w", err)
	}
	return job, true, nil
}

// CompleteAuditExportJob records a produced artifact and its signature. It is
// guarded by the attempt token so a reclaimed job is never overwritten.
func (s *Store) CompleteAuditExportJob(ctx context.Context, jobID string, attempt int,
	artifactPath, sha256Hex, signature, signaturePath, keyID string, recordCount int64,
	completedAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
UPDATE audit_export_jobs
SET status = 'completed', artifact_path = $3, artifact_sha256 = $4,
    signature = $5, signature_path = $6, key_id = $7, error = '',
    filter = jsonb_set(COALESCE(filter, '{}'::jsonb), '{record_count}', to_jsonb($8::bigint), true),
    completed_at = $9, lease_until = NULL, next_attempt_at = NULL, updated_at = $9
WHERE id = $1 AND status = 'running' AND attempts = $2`,
		jobID, attempt, artifactPath, sha256Hex, signature, signaturePath, keyID, recordCount, completedAt)
	if err != nil {
		return fmt.Errorf("完成审计导出任务: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("audit: 导出任务租约已失效")
	}
	return nil
}

// RetryAuditExportJob returns a failed attempt to the retry queue with backoff.
func (s *Store) RetryAuditExportJob(ctx context.Context, jobID string, attempt int, message string, retryAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
UPDATE audit_export_jobs
SET status = 'retry', error = $3, next_attempt_at = $4,
    lease_until = NULL, updated_at = now()
WHERE id = $1 AND status = 'running' AND attempts = $2`,
		jobID, attempt, message, retryAt)
	if err != nil {
		return fmt.Errorf("重试审计导出任务: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("audit: 导出任务租约已失效")
	}
	return nil
}

// FailAuditExportJob marks an attempt terminal after the retry budget is spent.
func (s *Store) FailAuditExportJob(ctx context.Context, jobID string, attempt int, message string, completedAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
UPDATE audit_export_jobs
SET status = 'failed', error = $3, completed_at = $4,
    lease_until = NULL, next_attempt_at = NULL, updated_at = $4
WHERE id = $1 AND status = 'running' AND attempts = $2`,
		jobID, attempt, message, completedAt)
	if err != nil {
		return fmt.Errorf("标记审计导出任务失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("audit: 导出任务租约已失效")
	}
	return nil
}

type auditExportJobScanner interface {
	Scan(dest ...any) error
}

func scanAuditExportJob(row auditExportJobScanner) (audit.ExportJob, error) {
	var job audit.ExportJob
	var filter []byte
	var startedAt, completedAt, nextAttemptAt, leaseUntil *time.Time
	if err := row.Scan(&job.ID, &job.OrgID, &job.Status, &filter, &job.Format,
		&job.RequestedBy, &job.ArtifactPath, &job.ArtifactSHA256, &job.Signature,
		&job.SignaturePath, &job.KeyID, &job.Error, &job.CreatedAt, &startedAt,
		&completedAt, &job.Attempts, &nextAttemptAt, &leaseUntil); err != nil {
		return audit.ExportJob{}, err
	}
	decoded, count, err := decodeAuditExportEnvelope(filter)
	if err != nil {
		return audit.ExportJob{}, err
	}
	job.Filter = decoded
	job.RecordCount = count
	job.StartedAt = startedAt
	job.CompletedAt = completedAt
	job.NextAttemptAt = nextAttemptAt
	job.LeaseUntil = leaseUntil
	return job, nil
}
