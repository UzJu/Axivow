package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// ErrAuditSignerNotConfigured reports a checkpoint request when the deployment
// has no audit signer. An unsigned checkpoint would anchor nothing, so it is
// rejected instead of stored as if it were signed.
var ErrAuditSignerNotConfigured = audit.ErrSignerNotConfigured

// ErrAuditCheckpointNotFound reports an unknown checkpoint seq for the
// organization.
var ErrAuditCheckpointNotFound = audit.ErrCheckpointNotFound

const (
	auditCheckpointDefaultLimit = 50
	auditCheckpointMaxLimit     = 200
)

// CreateAuditCheckpoint anchors and signs the current chain head. The head is
// locked for the duration so the captured (seq, hash) is a real point of the
// chain. Repeated calls at the same seq are idempotent: the existing checkpoint
// is returned instead of accumulating duplicates (seq is unique per org).
func (s *Store) CreateAuditCheckpoint(ctx context.Context, orgID string) (audit.Checkpoint, error) {
	if orgID == "" {
		return audit.Checkpoint{}, errors.New("审计 checkpoint 缺少组织")
	}
	if s.auditSigner == nil {
		return audit.Checkpoint{}, ErrAuditSignerNotConfigured
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return audit.Checkpoint{}, fmt.Errorf("开始 checkpoint 事务: %w", err)
	}
	defer tx.Rollback(ctx)

	var nextSeq int64 = 1
	var lastHash string
	err = tx.QueryRow(ctx, `
SELECT next_seq, last_hash FROM audit_chain_heads
WHERE organization_id = $1
FOR UPDATE`, orgID).Scan(&nextSeq, &lastHash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return audit.Checkpoint{}, fmt.Errorf("锁定审计链头: %w", err)
	}
	seq := nextSeq - 1
	if seq < 0 {
		seq = 0
	}
	signature, keyID, err := audit.SignCheckpointHex(s.auditSigner, orgID, seq, lastHash)
	if err != nil {
		return audit.Checkpoint{}, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO audit_checkpoints (organization_id, seq, hash, signature, key_id)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (organization_id, seq) DO NOTHING`, orgID, seq, lastHash, signature, keyID); err != nil {
		return audit.Checkpoint{}, fmt.Errorf("写入审计 checkpoint: %w", err)
	}
	// An earlier unsigned/older-key row at the same seq is upgraded only when it
	// has no signature; a signed checkpoint is never rewritten.
	if _, err := tx.Exec(ctx, `
UPDATE audit_checkpoints SET signature = $3, key_id = $4
WHERE organization_id = $1 AND seq = $2 AND signature = ''`, orgID, seq, signature, keyID); err != nil {
		return audit.Checkpoint{}, fmt.Errorf("补签名审计 checkpoint: %w", err)
	}

	checkpoint, err := scanAuditCheckpoint(tx.QueryRow(ctx, `
SELECT id, seq, hash, signature, key_id, created_at
FROM audit_checkpoints WHERE organization_id = $1 AND seq = $2`, orgID, seq), orgID)
	if err != nil {
		return audit.Checkpoint{}, fmt.Errorf("读取审计 checkpoint: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return audit.Checkpoint{}, fmt.Errorf("提交 checkpoint 事务: %w", err)
	}
	return checkpoint, nil
}

func (s *Store) ListAuditCheckpoints(ctx context.Context, orgID, cursor string, limit int) ([]audit.Checkpoint, string, error) {
	if orgID == "" {
		return nil, "", errors.New("审计 checkpoint 查询缺少组织")
	}
	if limit <= 0 {
		limit = auditCheckpointDefaultLimit
	}
	if limit > auditCheckpointMaxLimit {
		limit = auditCheckpointMaxLimit
	}
	args := []any{orgID}
	query := `
SELECT id, seq, hash, signature, key_id, created_at
FROM audit_checkpoints WHERE organization_id = $1`
	if cursor != "" {
		seq, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil {
			return nil, "", fmt.Errorf("审计 checkpoint 游标无效: %w", err)
		}
		args = append(args, seq)
		query += fmt.Sprintf(` AND seq < $%d`, len(args))
	}
	args = append(args, limit+1)
	query += fmt.Sprintf(` ORDER BY seq DESC LIMIT $%d`, len(args))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("查询审计 checkpoint: %w", err)
	}
	defer rows.Close()

	out := make([]audit.Checkpoint, 0, limit)
	for rows.Next() {
		checkpoint, err := scanAuditCheckpoint(rows, orgID)
		if err != nil {
			return nil, "", err
		}
		out = append(out, checkpoint)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("读取审计 checkpoint: %w", err)
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = strconv.FormatInt(out[len(out)-1].Seq, 10)
	}
	return out, next, nil
}

// VerifyAuditCheckpoint verifies the checkpoint signature with the pinned
// deployment key and recomputes the stored entry at seq. A checkpoint proves
// the signed hash existed; it cannot prove ancestors were not rewritten.
func (s *Store) VerifyAuditCheckpoint(ctx context.Context, orgID string, seq int64) (audit.CheckpointVerification, error) {
	if orgID == "" {
		return audit.CheckpointVerification{}, errors.New("审计 checkpoint 校验缺少组织")
	}
	result := audit.CheckpointVerification{
		Seq:              seq,
		VerifiedAtUnixMs: time.Now().UTC().UnixMilli(),
	}
	if len(s.auditVerifyKey) == 0 {
		result.Reason = audit.VerifyReasonVerifierUnavailable
		return result, nil
	}
	checkpoint, err := scanAuditCheckpoint(s.pool.QueryRow(ctx, `
SELECT id, seq, hash, signature, key_id, created_at
FROM audit_checkpoints WHERE organization_id = $1 AND seq = $2`, orgID, seq), orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		result.Reason = audit.VerifyReasonCheckpointMissing
		return result, nil
	}
	if err != nil {
		return audit.CheckpointVerification{}, err
	}
	result.CheckpointHash = checkpoint.Hash
	result.KeyID = checkpoint.KeyID

	if err := audit.VerifyCheckpointSignature(s.auditVerifyKey, checkpoint); err != nil {
		result.Reason = audit.VerifyReasonCheckpointSignature
		return result, nil
	}
	result.SignatureValid = true
	if pinned := audit.KeyIDForPublicKey(s.auditVerifyKey); checkpoint.KeyID != pinned {
		result.Reason = audit.VerifyReasonCheckpointKeyMismatch
		return result, nil
	}

	prunedThrough, _, err := s.auditPruneBoundary(ctx, orgID)
	if err != nil {
		return audit.CheckpointVerification{}, err
	}
	result.PrunedThrough = prunedThrough
	if prunedThrough > 0 && seq <= prunedThrough {
		result.Reason = audit.VerifyReasonCheckpointPruned
		return result, nil
	}
	// The genesis checkpoint (empty chain) has no row to recompute; it is valid
	// only if it signs the empty head.
	if seq == 0 {
		result.HashMatch = checkpoint.Hash == ""
		result.OK = result.HashMatch
		if !result.HashMatch {
			result.Reason = audit.VerifyReasonHashMismatch
		}
		return result, nil
	}

	var entry audit.Entry
	entry, err = scanAuditEntry(s.pool.QueryRow(ctx, `SELECT `+auditEntryColumns+`
FROM audit_events WHERE organization_id = $1 AND seq = $2`, orgID, seq), orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		result.Reason = audit.VerifyReasonMissingPredecessor
		return result, nil
	}
	if err != nil {
		return audit.CheckpointVerification{}, err
	}
	chainHash, _, err := audit.ChainHash(entry.PrevHash, entry)
	if err != nil {
		return audit.CheckpointVerification{}, err
	}
	result.ChainHash = chainHash
	result.HashMatch = chainHash == checkpoint.Hash && entry.Hash == checkpoint.Hash
	if !result.HashMatch {
		result.Reason = audit.VerifyReasonHashMismatch
		return result, nil
	}
	result.OK = true
	return result, nil
}

type auditCheckpointScanner interface {
	Scan(dest ...any) error
}

func scanAuditCheckpoint(row auditCheckpointScanner, orgID string) (audit.Checkpoint, error) {
	var checkpoint audit.Checkpoint
	if err := row.Scan(&checkpoint.ID, &checkpoint.Seq, &checkpoint.Hash,
		&checkpoint.Signature, &checkpoint.KeyID, &checkpoint.CreatedAt); err != nil {
		return audit.Checkpoint{}, err
	}
	checkpoint.OrgID = orgID
	checkpoint.Signed = checkpoint.Signature != "" && checkpoint.KeyID != ""
	return checkpoint, nil
}
