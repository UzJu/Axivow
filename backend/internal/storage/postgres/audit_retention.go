package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// ErrAuditLegalHoldNotFound reports an unknown legal hold for the organization.
var ErrAuditLegalHoldNotFound = audit.ErrLegalHoldNotFound

const auditRetentionMetaVersion = "audit-retention-1"

const auditLegalHoldColumns = `id, scope, action, target_type, target_id,
	from_seq, to_seq, reason, created_by, created_at, released_at, released_by`

// auditPruneBoundary returns the highest seq already removed by retention and
// the hash of that last removed entry. Zero means nothing has been pruned.
func (s *Store) auditPruneBoundary(ctx context.Context, orgID string) (int64, string, error) {
	var seq int64
	var hash string
	err := s.pool.QueryRow(ctx, `
SELECT pruned_through_seq, prev_hash FROM audit_chain_prunes
WHERE organization_id = $1`, orgID).Scan(&seq, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("读取审计保留边界: %w", err)
	}
	return seq, hash, nil
}

// AuditOrganizationsBefore lists organizations that still have ledger rows
// older than the cutoff and no active global legal hold. Per-action/target/range
// holds do not exclude the organization; PruneAuditEvents evaluates them.
//
// The organization list comes from the bounded loose scan (one index probe per
// organization) instead of a DISTINCT over every partition; the per-org
// occurred_at probe and the hold check are index lookups.
func (s *Store) AuditOrganizationsBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, auditOrgsLooseScan+`
SELECT e.organization_id::text
FROM event_orgs e
WHERE e.organization_id IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM audit_events x
      WHERE x.organization_id = e.organization_id
        AND x.occurred_at < $1
  )
  AND NOT EXISTS (
      SELECT 1 FROM audit_legal_holds h
      WHERE h.organization_id = e.organization_id
        AND h.released_at IS NULL
        AND h.scope = 'global'
  )
ORDER BY 1`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("查询待保留清理的组织: %w", err)
	}
	defer rows.Close()
	var orgs []string
	for rows.Next() {
		var orgID string
		if err := rows.Scan(&orgID); err != nil {
			return nil, err
		}
		orgs = append(orgs, orgID)
	}
	return orgs, rows.Err()
}

// PruneAuditEvents deletes a contiguous, fully expired seq prefix for one
// organization. Hash partitioning prevents DROP PARTITION by time, so rows are
// deleted through the controlled maintenance path: the same transaction sets
// axivow.audit_maintenance=on (the trigger only honors it for DELETE), removes
// the rows, records the prune boundary and appends an audit.retention ledger
// event. A signed checkpoint must already exist for checkpointSeq; the worker
// creates it before calling this method.
//
// The prefix stops at the first row that is still within retention or covered
// by an active hold, so the retained chain never has an interior gap.
func (s *Store) PruneAuditEvents(ctx context.Context, orgID string, cutoff time.Time, checkpointSeq int64) (audit.PruneResult, error) {
	result := audit.PruneResult{OrgID: orgID, CheckpointSeq: checkpointSeq}
	if orgID == "" {
		return result, errors.New("审计保留清理缺少组织")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return result, fmt.Errorf("开始审计保留事务: %w", err)
	}
	defer tx.Rollback(ctx)

	var globalHold bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM audit_legal_holds
    WHERE organization_id = $1 AND released_at IS NULL AND scope = 'global'
)`, orgID).Scan(&globalHold); err != nil {
		return result, fmt.Errorf("检查全局法律保留: %w", err)
	}
	if globalHold {
		result.Skipped = true
		result.Reason = "active_global_legal_hold"
		return result, nil
	}

	previousThrough, _, err := s.auditPruneBoundaryTx(ctx, tx, orgID)
	if err != nil {
		return result, err
	}
	result.PreviousSeq = previousThrough

	// Only a contiguous, fully deletable prefix may be removed. Instead of
	// materialising every row and running a window function over the whole
	// organization (which sorts the chain on every retention run), locate the
	// first non-deletable seq through the (organization_id, seq) index and stop
	// there: everything before it is the prefix. The min/max bounds come from the
	// same index, so an all-expired chain costs one ascending walk with no sort
	// and an empty prefix keeps the historical 0 boundary.
	var prunedThrough int64
	if err := tx.QueryRow(ctx, `
WITH blocker AS (
    SELECT e.seq
    FROM audit_events e
    WHERE e.organization_id = $1
      AND (e.occurred_at >= $2 OR EXISTS (
          SELECT 1 FROM audit_legal_holds h
          WHERE h.organization_id = e.organization_id
            AND h.released_at IS NULL
            AND (
                h.scope = 'global'
                OR (h.scope = 'action'
                    AND (e.action = h.action
                         OR left(e.action, length(h.action) + 1) = h.action || '.'))
                OR (h.scope = 'target'
                    AND e.target_id = h.target_id
                    AND (h.target_type = '' OR e.target_type = h.target_type))
                OR (h.scope = 'range'
                    AND (h.from_seq = 0 OR e.seq >= h.from_seq)
                    AND (h.to_seq = 0 OR e.seq <= h.to_seq))
            )
      ))
    ORDER BY e.seq
    LIMIT 1
), bounds AS (
    SELECT MIN(seq) AS min_seq, MAX(seq) AS max_seq
    FROM audit_events WHERE organization_id = $1
)
SELECT CASE
    WHEN bounds.max_seq IS NULL THEN 0
    WHEN (SELECT seq FROM blocker) IS NULL THEN bounds.max_seq
    WHEN (SELECT seq FROM blocker) = bounds.min_seq THEN 0
    ELSE (SELECT seq FROM blocker) - 1
END
FROM bounds`, orgID, cutoff).Scan(&prunedThrough); err != nil {
		return result, fmt.Errorf("计算审计保留前缀: %w", err)
	}
	result.PrunedThrough = prunedThrough
	if prunedThrough <= previousThrough {
		result.Skipped = true
		result.Reason = "nothing_expired"
		return result, nil
	}

	var boundaryHash string
	if err := tx.QueryRow(ctx, `
SELECT hash FROM audit_events WHERE organization_id = $1 AND seq = $2`,
		orgID, prunedThrough).Scan(&boundaryHash); err != nil {
		return result, fmt.Errorf("读取保留边界 hash: %w", err)
	}
	result.BoundaryHash = boundaryHash

	// Only this maintenance transaction may delete; the trigger checks the
	// local setting for DELETE and still rejects UPDATE.
	if _, err := tx.Exec(ctx, `SET LOCAL axivow.audit_maintenance = 'on'`); err != nil {
		return result, fmt.Errorf("开启审计维护模式: %w", err)
	}
	tag, err := tx.Exec(ctx, `
DELETE FROM audit_events WHERE organization_id = $1 AND seq <= $2`,
		orgID, prunedThrough)
	if err != nil {
		return result, fmt.Errorf("删除过期审计事件: %w", err)
	}
	result.DeletedCount = tag.RowsAffected()

	if _, err := tx.Exec(ctx, `
INSERT INTO audit_chain_prunes
  (organization_id, pruned_through_seq, prev_hash, checkpoint_seq, deleted_count, pruned_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (organization_id) DO UPDATE
SET pruned_through_seq = EXCLUDED.pruned_through_seq,
    prev_hash = EXCLUDED.prev_hash,
    checkpoint_seq = EXCLUDED.checkpoint_seq,
    deleted_count = audit_chain_prunes.deleted_count + EXCLUDED.deleted_count,
    pruned_at = now()`,
		orgID, prunedThrough, boundaryHash, checkpointSeq, result.DeletedCount); err != nil {
		return result, fmt.Errorf("记录审计保留边界: %w", err)
	}

	// Meta audit: record what the maintenance path removed. This write goes
	// through the normal append path, so it is signed and chained like any other
	// event; it is recent and therefore outside the pruned prefix.
	meta := audit.Entry{
		Source:        audit.SourceWorker,
		ActorType:     "system",
		Action:        "audit.retention",
		ActionVersion: auditRetentionMetaVersion,
		TargetType:    "audit_chain",
		TargetID:      "default",
		Outcome:       audit.OutcomeSucceeded,
		ReasonCode:    "retention_cleanup",
		Reason:        "按保留策略删除过期审计事件",
		ChainID:       "default",
		Payload: map[string]any{
			"cutoff":                  cutoff.UTC().Format(time.RFC3339),
			"pruned_through_seq":      prunedThrough,
			"previous_pruned_through": previousThrough,
			"deleted_count":           result.DeletedCount,
			"boundary_hash":           boundaryHash,
			"checkpoint_seq":          checkpointSeq,
		},
		RedactionVersion: "system-1",
	}
	if _, err := s.AppendAuditEventTx(ctx, tx, orgID, meta); err != nil {
		return result, fmt.Errorf("写入审计保留元事件: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return result, fmt.Errorf("提交审计保留事务: %w", err)
	}
	return result, nil
}

func (s *Store) auditPruneBoundaryTx(ctx context.Context, tx pgx.Tx, orgID string) (int64, string, error) {
	var seq int64
	var hash string
	err := tx.QueryRow(ctx, `
SELECT pruned_through_seq, prev_hash FROM audit_chain_prunes
WHERE organization_id = $1`, orgID).Scan(&seq, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("读取审计保留边界: %w", err)
	}
	return seq, hash, nil
}

// CreateAuditLegalHold stores one hold. Validation is repeated here so the
// store never trusts an HTTP-layer check.
func (s *Store) CreateAuditLegalHold(ctx context.Context, orgID string, hold audit.LegalHold) (audit.LegalHold, error) {
	if orgID == "" {
		return audit.LegalHold{}, errors.New("法律保留缺少组织")
	}
	switch hold.Scope {
	case audit.LegalHoldScopeGlobal:
	case audit.LegalHoldScopeAction:
		if hold.Action == "" {
			return audit.LegalHold{}, errors.New("action 范围的法律保留需要 action")
		}
	case audit.LegalHoldScopeTarget:
		if hold.TargetID == "" {
			return audit.LegalHold{}, errors.New("target 范围的法律保留需要 target_id")
		}
	case audit.LegalHoldScopeRange:
		if hold.FromSeq == 0 && hold.ToSeq == 0 {
			return audit.LegalHold{}, errors.New("range 范围的法律保留至少需要 from_seq 或 to_seq")
		}
		if hold.FromSeq > 0 && hold.ToSeq > 0 && hold.ToSeq < hold.FromSeq {
			return audit.LegalHold{}, errors.New("to_seq 不能小于 from_seq")
		}
	default:
		return audit.LegalHold{}, fmt.Errorf("未知的法律保留范围 %q", hold.Scope)
	}
	if hold.Reason == "" {
		return audit.LegalHold{}, errors.New("法律保留需要 reason")
	}
	created, err := scanAuditLegalHold(s.pool.QueryRow(ctx, `
INSERT INTO audit_legal_holds
  (organization_id, scope, action, target_type, target_id, from_seq, to_seq, reason, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING `+auditLegalHoldColumns,
		orgID, hold.Scope, hold.Action, hold.TargetType, hold.TargetID,
		hold.FromSeq, hold.ToSeq, hold.Reason, hold.CreatedBy))
	if err != nil {
		return audit.LegalHold{}, fmt.Errorf("创建法律保留: %w", err)
	}
	return created, nil
}

// ListAuditLegalHolds returns a keyset page ordered by created_at DESC.
// The cursor is "<RFC3339Nano>|<id>" from the last row of the previous page.
func (s *Store) ListAuditLegalHolds(ctx context.Context, orgID, cursor string, limit int) ([]audit.LegalHold, string, error) {
	if orgID == "" {
		return nil, "", errors.New("法律保留查询缺少组织")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	query := `
SELECT ` + auditLegalHoldColumns + ` FROM audit_legal_holds
WHERE organization_id = $1`
	args := []any{orgID}
	if cursor != "" {
		parts := strings.SplitN(cursor, "|", 2)
		if len(parts) != 2 {
			return nil, "", fmt.Errorf("法律保留游标无效")
		}
		at, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return nil, "", fmt.Errorf("法律保留游标无效")
		}
		args = append(args, at, parts[1])
		query += fmt.Sprintf(` AND (created_at, id) < ($%d, $%d)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	query += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("查询法律保留: %w", err)
	}
	defer rows.Close()
	out := []audit.LegalHold{}
	var next string
	for rows.Next() {
		hold, err := scanAuditLegalHold(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, hold)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = last.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + last.ID
	}
	return out, next, nil
}

// CountAuditLegalHolds counts holds for the organization and how many are
// still active. Order-independent, so it stays valid across pages.
func (s *Store) CountAuditLegalHolds(ctx context.Context, orgID string) (int, int, error) {
	if orgID == "" {
		return 0, 0, errors.New("法律保留查询缺少组织")
	}
	var total, active int
	err := s.pool.QueryRow(ctx, `
SELECT count(*), count(*) FILTER (WHERE released_at IS NULL)
FROM audit_legal_holds
WHERE organization_id = $1`, orgID).Scan(&total, &active)
	if err != nil {
		return 0, 0, fmt.Errorf("统计法律保留: %w", err)
	}
	return total, active, nil
}

// ReleaseAuditLegalHold marks a hold released. Releasing an already released
// hold is idempotent and returns the current row.
func (s *Store) ReleaseAuditLegalHold(ctx context.Context, orgID, holdID, releasedBy string) (audit.LegalHold, error) {
	if orgID == "" || holdID == "" {
		return audit.LegalHold{}, ErrAuditLegalHoldNotFound
	}
	released, err := scanAuditLegalHold(s.pool.QueryRow(ctx, `
UPDATE audit_legal_holds
SET released_at = now(), released_by = $3
WHERE organization_id = $1 AND id = $2 AND released_at IS NULL
RETURNING `+auditLegalHoldColumns, orgID, holdID, releasedBy))
	if err == nil {
		return released, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) && !isInvalidUUID(err) {
		return audit.LegalHold{}, fmt.Errorf("释放法律保留: %w", err)
	}
	current, getErr := scanAuditLegalHold(s.pool.QueryRow(ctx, `
SELECT `+auditLegalHoldColumns+` FROM audit_legal_holds
WHERE organization_id = $1 AND id = $2`, orgID, holdID))
	if errors.Is(getErr, pgx.ErrNoRows) || isInvalidUUID(getErr) {
		return audit.LegalHold{}, ErrAuditLegalHoldNotFound
	}
	if getErr != nil {
		return audit.LegalHold{}, getErr
	}
	return current, nil
}

type auditLegalHoldScanner interface {
	Scan(dest ...any) error
}

func scanAuditLegalHold(row auditLegalHoldScanner) (audit.LegalHold, error) {
	var hold audit.LegalHold
	var releasedAt *time.Time
	if err := row.Scan(&hold.ID, &hold.Scope, &hold.Action, &hold.TargetType,
		&hold.TargetID, &hold.FromSeq, &hold.ToSeq, &hold.Reason, &hold.CreatedBy,
		&hold.CreatedAt, &releasedAt, &hold.ReleasedBy); err != nil {
		return audit.LegalHold{}, err
	}
	hold.ReleasedAt = releasedAt
	hold.Active = releasedAt == nil
	return hold, nil
}
