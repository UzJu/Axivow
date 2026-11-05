package postgres

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// ErrAuditSeqProvided reports a caller trying to choose the sequence number.
// Sequence numbers are allocated by audit_chain_heads under a row lock so a
// concurrent append can never fork or skip the chain.
var ErrAuditSeqProvided = errors.New("audit: caller-supplied seq is not allowed")

// auditEntryColumns is the scan order shared by every ledger read.
const auditEntryColumns = `id, seq, occurred_at, recorded_at, source, actor_type, actor_id,
	actor_snapshot, on_behalf_of, action, action_version, target_type, target_id,
	target_snapshot, outcome, reason_code, reason, request_id, trace_id, command_id,
	approval_id, payload, redaction_version, prev_hash, hash, signature, key_id, chain_id`

type auditEntryScanner interface {
	Scan(dest ...any) error
}

// AppendAuditEvent appends one entry to the organization chain in its own
// transaction. Business flows that must be fail-closed should call
// AppendAuditEventTx inside the same transaction instead; this helper is for
// flows that have no surrounding business write.
func (s *Store) AppendAuditEvent(ctx context.Context, orgID string, e audit.Entry) (audit.Entry, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return audit.Entry{}, fmt.Errorf("开始审计事务: %w", err)
	}
	defer tx.Rollback(ctx)

	written, err := s.AppendAuditEventTx(ctx, tx, orgID, e)
	if err != nil {
		return audit.Entry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return audit.Entry{}, fmt.Errorf("提交审计事务: %w", err)
	}
	return written, nil
}

// AppendAuditEventTx appends one entry using the caller's transaction. The
// chain head row is locked for update before the sequence number is assigned,
// so concurrent appends serialize and the audit write commits or rolls back
// together with the business change. Errors are returned unchanged; callers
// must not continue past a failed audit write.
func (s *Store) AppendAuditEventTx(ctx context.Context, tx pgx.Tx, orgID string, e audit.Entry) (audit.Entry, error) {
	if orgID == "" {
		return audit.Entry{}, errors.New("审计事件缺少组织")
	}
	if e.OrgID != "" && e.OrgID != orgID {
		return audit.Entry{}, fmt.Errorf("审计事件组织不匹配: %s != %s", e.OrgID, orgID)
	}
	if e.Seq != 0 {
		return audit.Entry{}, ErrAuditSeqProvided
	}

	var err error
	if e.ID == "" {
		e.ID, err = newAuditEntryID()
		if err != nil {
			return audit.Entry{}, fmt.Errorf("生成审计事件 ID: %w", err)
		}
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if e.RecordedAt.IsZero() {
		e.RecordedAt = now
	}
	e.RecordedAt = e.RecordedAt.UTC().Truncate(time.Microsecond)
	if e.OccurredAt.IsZero() {
		e.OccurredAt = e.RecordedAt
	}
	e.OccurredAt = e.OccurredAt.UTC().Truncate(time.Microsecond)

	if e.ActorSnapshot == nil {
		e.ActorSnapshot = map[string]any{}
	}
	if e.TargetSnapshot == nil {
		e.TargetSnapshot = map[string]any{}
	}
	if e.Payload == nil {
		e.Payload = map[string]any{}
	}
	actorSnapshot, err := json.Marshal(e.ActorSnapshot)
	if err != nil {
		return audit.Entry{}, fmt.Errorf("序列化 actor_snapshot: %w", err)
	}
	targetSnapshot, err := json.Marshal(e.TargetSnapshot)
	if err != nil {
		return audit.Entry{}, fmt.Errorf("序列化 target_snapshot: %w", err)
	}
	payload, err := json.Marshal(e.Payload)
	if err != nil {
		return audit.Entry{}, fmt.Errorf("序列化 payload: %w", err)
	}

	// Create the chain head once, then lock it. ON CONFLICT DO NOTHING makes the
	// first append safe under concurrency; the SELECT ... FOR UPDATE that
	// follows serializes every append for the organization.
	if _, err := tx.Exec(ctx, `
INSERT INTO audit_chain_heads (organization_id) VALUES ($1)
ON CONFLICT (organization_id) DO NOTHING`, orgID); err != nil {
		return audit.Entry{}, fmt.Errorf("初始化审计链头: %w", err)
	}

	var nextSeq int64
	var lastHash string
	if err := tx.QueryRow(ctx, `
SELECT next_seq, last_hash FROM audit_chain_heads
WHERE organization_id = $1
FOR UPDATE`, orgID).Scan(&nextSeq, &lastHash); err != nil {
		return audit.Entry{}, fmt.Errorf("锁定审计链头: %w", err)
	}

	e.OrgID = orgID
	e.Seq = nextSeq
	e.PrevHash = lastHash
	hash, _, err := audit.ChainHash(e.PrevHash, e)
	if err != nil {
		return audit.Entry{}, err
	}
	e.Hash = hash
	// The signature covers the chain hash (not the other way around), so it can
	// be verified offline without changing the hash algorithm. Without a signer
	// the row stays explicitly unsigned; it is never marked as signed.
	signature, keyID, err := audit.SignEntryHex(s.auditSigner, e)
	if err != nil {
		return audit.Entry{}, err
	}
	e.Signature = signature
	e.KeyID = keyID

	var approvalID any
	if e.ApprovalID != "" {
		approvalID = e.ApprovalID
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO audit_events
  (organization_id, id, seq, occurred_at, recorded_at, source, actor_type, actor_id,
   actor_snapshot, on_behalf_of, action, action_version, target_type, target_id,
   target_snapshot, outcome, reason_code, reason, request_id, trace_id, command_id,
   approval_id, payload, redaction_version, prev_hash, hash, signature, key_id, chain_id)
VALUES
  ($1, $2, $3, $4, $5, $6, $7, $8,
   $9, $10, $11, $12, $13, $14,
   $15, $16, $17, $18, $19, $20, $21,
   $22, $23, $24, $25, $26, $27, $28, $29)`,
		e.OrgID, e.ID, e.Seq, e.OccurredAt, e.RecordedAt, e.Source, e.ActorType, e.ActorID,
		actorSnapshot, e.OnBehalfOf, e.Action, e.ActionVersion, e.TargetType, e.TargetID,
		targetSnapshot, e.Outcome, e.ReasonCode, e.Reason, e.RequestID, e.TraceID, e.CommandID,
		approvalID, payload, e.RedactionVersion, e.PrevHash, e.Hash, e.Signature, e.KeyID, e.ChainID); err != nil {
		return audit.Entry{}, fmt.Errorf("写入审计事件 seq %d: %w", e.Seq, err)
	}

	if _, err := tx.Exec(ctx, `
UPDATE audit_chain_heads
SET next_seq = $2, last_hash = $3, updated_at = now()
WHERE organization_id = $1`, orgID, e.Seq+1, e.Hash); err != nil {
		return audit.Entry{}, fmt.Errorf("更新审计链头: %w", err)
	}

	return e, nil
}

// AuditChainHead returns the organization's append cursor. An organization
// without any appends reports the default head (next_seq 1, empty last hash)
// instead of an error.
func (s *Store) AuditChainHead(ctx context.Context, orgID string) (audit.ChainHead, error) {
	head := audit.ChainHead{OrgID: orgID, NextSeq: 1}
	err := s.pool.QueryRow(ctx, `
SELECT next_seq, last_hash, updated_at FROM audit_chain_heads
WHERE organization_id = $1`, orgID).Scan(&head.NextSeq, &head.LastHash, &head.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return head, nil
	}
	if err != nil {
		return audit.ChainHead{}, err
	}
	return head, nil
}

// VerifyAuditChain verifies the contiguous seq range [fromSeq, toSeq] of the
// organization chain. fromSeq < 1 starts at the chain origin; toSeq <= 0 means
// "up to the newest entry". When the range starts after seq 1, the hash of
// seq-1 is loaded and used as the expected predecessor, so a missing or
// rewritten predecessor is reported as a verification failure rather than
// silently accepted.
func (s *Store) VerifyAuditChain(ctx context.Context, orgID string, fromSeq, toSeq int64) (audit.Verification, error) {
	if fromSeq < 1 {
		fromSeq = 1
	}
	if toSeq > 0 && toSeq < fromSeq {
		return audit.Verification{OK: true}, nil
	}

	// Retention may have deleted a contiguous seq prefix. The prune boundary
	// stores the hash of the last removed entry, so the retained chain still has
	// an expected predecessor instead of an unverifiable gap.
	prunedThrough, pruneHash, err := s.auditPruneBoundary(ctx, orgID)
	if err != nil {
		return audit.Verification{}, err
	}
	if prunedThrough > 0 && fromSeq <= prunedThrough {
		if toSeq > 0 && toSeq <= prunedThrough {
			return audit.Verification{OK: true, PrunedThrough: prunedThrough}, nil
		}
		fromSeq = prunedThrough + 1
	}

	expectedFirstPrev := ""
	if fromSeq > 1 {
		if prunedThrough > 0 && fromSeq == prunedThrough+1 {
			expectedFirstPrev = pruneHash
		} else {
			err := s.pool.QueryRow(ctx, `
SELECT hash FROM audit_events WHERE organization_id = $1 AND seq = $2`,
				orgID, fromSeq-1).Scan(&expectedFirstPrev)
			if errors.Is(err, pgx.ErrNoRows) {
				return audit.Verification{
					OK:            false,
					FirstSeq:      fromSeq,
					FailureIndex:  1,
					FailureSeq:    fromSeq,
					Reason:        audit.VerifyReasonMissingPredecessor,
					PrunedThrough: prunedThrough,
				}, nil
			}
			if err != nil {
				return audit.Verification{}, err
			}
		}
	}

	query := `SELECT ` + auditEntryColumns + `
FROM audit_events WHERE organization_id = $1 AND seq >= $2`
	args := []any{orgID, fromSeq}
	if toSeq > 0 {
		args = append(args, toSeq)
		query += " AND seq <= $3"
	}
	query += " ORDER BY seq ASC"

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return audit.Verification{}, err
	}
	defer rows.Close()

	var entries []audit.Entry
	for rows.Next() {
		entry, err := scanAuditEntry(rows, orgID)
		if err != nil {
			return audit.Verification{}, err
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return audit.Verification{}, err
	}

	verification, err := audit.VerifyEntries(entries, expectedFirstPrev)
	verification.PrunedThrough = prunedThrough
	return verification, err
}

// auditListDefaultLimit is used when a caller does not set a page size.
// auditListMaxLimit leaves room for the synchronous export handler to request
// one extra row and detect an oversized range without a second count query.
const (
	auditListDefaultLimit = 50
	auditListMaxLimit     = 10001
)

// ListAuditEvents returns one organization's ledger entries ordered by seq
// ascending. All filters are applied in SQL and the cursor is the last seen
// seq, so an entry appended while paging is never skipped or duplicated. When
// more rows exist, the returned cursor is the seq of the last returned entry.
func (s *Store) ListAuditEvents(ctx context.Context, orgID string, filter audit.ListFilter) ([]audit.Entry, string, error) {
	if orgID == "" {
		return nil, "", errors.New("审计查询缺少组织")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = auditListDefaultLimit
	}
	if limit > auditListMaxLimit {
		limit = auditListMaxLimit
	}

	args := []any{orgID}
	conds := []string{"organization_id = $1"}
	push := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Action != "" {
		p := push(filter.Action)
		conds = append(conds, fmt.Sprintf(
			"(action = %s OR left(action, length(%s) + 1) = %s || '.')", p, p, p))
	}
	for _, field := range []struct{ column, value string }{
		{"target_type", filter.TargetType},
		{"target_id", filter.TargetID},
		{"request_id", filter.RequestID},
		{"command_id", filter.CommandID},
		{"chain_id", filter.ChainID},
		{"outcome", filter.Outcome},
	} {
		if field.value != "" {
			conds = append(conds, fmt.Sprintf("%s = %s", field.column, push(field.value)))
		}
	}
	if filter.ApprovalID != "" {
		// approval_id is uuid; compare as text so a malformed id is an empty
		// result instead of a database type error.
		conds = append(conds, fmt.Sprintf("COALESCE(approval_id::text, '') = %s", push(filter.ApprovalID)))
	}
	if filter.Cursor != "" {
		seq, err := strconv.ParseInt(filter.Cursor, 10, 64)
		if err != nil || seq < 0 {
			return nil, "", audit.ErrInvalidCursor
		}
		conds = append(conds, fmt.Sprintf("seq > %s", push(seq)))
	}
	if filter.FromSeq > 0 {
		conds = append(conds, fmt.Sprintf("seq >= %s", push(filter.FromSeq)))
	}
	if filter.ToSeq > 0 {
		conds = append(conds, fmt.Sprintf("seq <= %s", push(filter.ToSeq)))
	}
	if filter.Since != nil {
		conds = append(conds, fmt.Sprintf("occurred_at >= %s", push(*filter.Since)))
	}
	if filter.Until != nil {
		conds = append(conds, fmt.Sprintf("occurred_at < %s", push(*filter.Until)))
	}

	query := `SELECT ` + auditEntryColumns + ` FROM audit_events WHERE ` +
		strings.Join(conds, " AND ") +
		fmt.Sprintf(" ORDER BY seq ASC LIMIT %s", push(limit+1))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("查询审计账本: %w", err)
	}
	defer rows.Close()

	entries := make([]audit.Entry, 0, limit)
	for rows.Next() {
		entry, err := scanAuditEntry(rows, orgID)
		if err != nil {
			return nil, "", err
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("读取审计账本: %w", err)
	}

	next := ""
	if len(entries) > limit {
		entries = entries[:limit]
		next = strconv.FormatInt(entries[len(entries)-1].Seq, 10)
	}
	return entries, next, nil
}

// AppendAuditExportJob records a bounded export. The filter jsonb carries the
// caller's filter plus the record count because the table has no count column.
// Only the filter and artifact digest are stored, never the audit content.
func (s *Store) AppendAuditExportJob(ctx context.Context, orgID string, job audit.ExportJob) error {
	if orgID == "" {
		return errors.New("审计导出任务缺少组织")
	}
	status := job.Status
	if status == "" {
		status = "completed"
	}
	format := job.Format
	if format == "" {
		format = "jsonl"
	}
	filter := job.Filter
	if filter == nil {
		filter = map[string]any{}
	}
	envelope, err := json.Marshal(map[string]any{
		"filter":       filter,
		"record_count": job.RecordCount,
	})
	if err != nil {
		return fmt.Errorf("序列化审计导出过滤条件: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO audit_export_jobs
  (organization_id, status, filter, format, requested_by, artifact_path,
   artifact_sha256, error, started_at, completed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now(),
        CASE WHEN $2 = 'completed' THEN now() ELSE NULL END)`,
		orgID, status, envelope, format, job.RequestedBy, job.ArtifactPath,
		job.ArtifactSHA256, job.Error)
	if err != nil {
		return fmt.Errorf("写入审计导出任务: %w", err)
	}
	return nil
}

func scanAuditEntry(row auditEntryScanner, orgID string) (audit.Entry, error) {
	var e audit.Entry
	var actorSnapshot, targetSnapshot, payload []byte
	var approvalID *string
	err := row.Scan(&e.ID, &e.Seq, &e.OccurredAt, &e.RecordedAt, &e.Source, &e.ActorType,
		&e.ActorID, &actorSnapshot, &e.OnBehalfOf, &e.Action, &e.ActionVersion,
		&e.TargetType, &e.TargetID, &targetSnapshot, &e.Outcome, &e.ReasonCode,
		&e.Reason, &e.RequestID, &e.TraceID, &e.CommandID, &approvalID, &payload,
		&e.RedactionVersion, &e.PrevHash, &e.Hash, &e.Signature, &e.KeyID, &e.ChainID)
	if err != nil {
		return audit.Entry{}, err
	}
	e.OrgID = orgID
	if approvalID != nil {
		e.ApprovalID = *approvalID
	}
	if e.ActorSnapshot, err = decodeAuditObject(actorSnapshot); err != nil {
		return audit.Entry{}, fmt.Errorf("解析 actor_snapshot: %w", err)
	}
	if e.TargetSnapshot, err = decodeAuditObject(targetSnapshot); err != nil {
		return audit.Entry{}, fmt.Errorf("解析 target_snapshot: %w", err)
	}
	if e.Payload, err = decodeAuditObject(payload); err != nil {
		return audit.Entry{}, fmt.Errorf("解析 payload: %w", err)
	}
	return e, nil
}

// decodeAuditObject decodes a jsonb object with UseNumber so numeric values
// round-trip through the hash chain without float64 precision loss.
func decodeAuditObject(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// newAuditEntryID returns a random RFC 4122 version 4 UUID. The id must exist
// before the hash is computed, so it is generated here instead of by the
// database default; the append-only row can never be updated afterwards.
func newAuditEntryID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// 安全动作审计（P3.1）。
//
// 动作创建、状态迁移、审批与过期都必须和审计事件在同一事务内提交：审计
// 写入失败时调用方不得继续提交，业务写入随事务回滚，形成 fail-closed。
// payload 只接受白名单顶层字段；嵌套对象中的敏感键在写入前替换为
// "[redacted]"，序列化后超过上限的 payload 直接拒绝。
const (
	controlActionAuditVersion = "control-action-1"
	approvalAuditVersion      = "approval-1"
	securityAuditRedaction    = "security-action-1"

	maxSecurityAuditPayloadBytes = 32 * 1024
)

var sensitiveAuditKeyFragments = []string{
	"password", "passwd", "secret", "token", "api_key", "apikey",
	"authorization", "cookie", "credential", "private_key", "signature",
}

var (
	actionCreateAuditPayloadKeys = map[string]struct{}{
		"action_id": {}, "status": {}, "required_capability": {},
		"intent_hash": {}, "approval_request_id": {},
	}
	actionTransitionAuditPayloadKeys = map[string]struct{}{
		"from_status": {}, "to_status": {}, "state_version": {}, "evidence": {},
	}
	approvalAuditPayloadKeys = map[string]struct{}{
		"request_id": {}, "grant_id": {}, "required_approvals": {},
		"approvals": {}, "final": {}, "request_revoked": {},
	}
)

// auditSourceForActorType maps a security-action actor to the ledger source.
// An empty actor type is recorded as the system principal.
func auditSourceForActorType(actorType string) (source, normalizedActorType string) {
	switch actorType {
	case "user":
		return audit.SourceHTTP, "user"
	case "agent":
		return audit.SourceAgentGRPC, "agent"
	case "", "system":
		return audit.SourceSystem, "system"
	default:
		return audit.SourceSystem, actorType
	}
}

// actionCreateAudit describes the ledger entry for a newly persisted action.
type actionCreateAudit struct {
	ActionType         string
	TargetType         string
	TargetID           string
	ActionID           string
	Status             string
	Reason             string
	RequiredCapability string
	IntentHash         string
	ApprovalRequestID  string
	ApprovalGrantID    string
	ActorType          string
	ActorID            string
}

func (s *Store) appendActionCreateAuditTx(ctx context.Context, tx pgx.Tx, orgID string, ev actionCreateAudit) error {
	source, actorType := auditSourceForActorType(ev.ActorType)
	outcome := audit.OutcomeRequested
	if ev.Status == "approved" {
		outcome = audit.OutcomeApproved
	}
	payload := map[string]any{
		"action_id":           ev.ActionID,
		"status":              ev.Status,
		"required_capability": ev.RequiredCapability,
		"intent_hash":         ev.IntentHash,
		"approval_request_id": ev.ApprovalRequestID,
	}
	return s.appendSecurityAuditTx(ctx, tx, orgID, audit.Entry{
		Source:        source,
		ActorType:     actorType,
		ActorID:       ev.ActorID,
		Action:        "action." + ev.ActionType,
		ActionVersion: controlActionAuditVersion,
		TargetType:    ev.TargetType,
		TargetID:      ev.TargetID,
		Outcome:       outcome,
		Reason:        ev.Reason,
		CommandID:     ev.ActionID,
		ApprovalID:    ev.ApprovalGrantID,
	}, payload, actionCreateAuditPayloadKeys)
}

// actionTransitionAudit describes one applied action status transition.
type actionTransitionAudit struct {
	TargetType   string
	TargetID     string
	ActionID     string
	ApprovalID   string
	Source       string // 为空时按 actor 类型推导；worker 过期显式传 worker
	ActorType    string
	ActorID      string
	Reason       string
	FromStatus   string
	ToStatus     string
	StateVersion int64
	Evidence     map[string]any
}

func (s *Store) appendActionTransitionAuditTx(ctx context.Context, tx pgx.Tx, orgID string, ev actionTransitionAudit) error {
	source, actorType := auditSourceForActorType(ev.ActorType)
	if ev.Source != "" {
		source = ev.Source
	}
	evidence := ev.Evidence
	if evidence == nil {
		evidence = map[string]any{}
	}
	payload := map[string]any{
		"from_status":   ev.FromStatus,
		"to_status":     ev.ToStatus,
		"state_version": ev.StateVersion,
		"evidence":      evidence,
	}
	return s.appendSecurityAuditTx(ctx, tx, orgID, audit.Entry{
		Source:        source,
		ActorType:     actorType,
		ActorID:       ev.ActorID,
		Action:        "action." + ev.ToStatus,
		ActionVersion: controlActionAuditVersion,
		TargetType:    ev.TargetType,
		TargetID:      ev.TargetID,
		Outcome:       ev.ToStatus,
		Reason:        ev.Reason,
		CommandID:     ev.ActionID,
		ApprovalID:    ev.ApprovalID,
	}, payload, actionTransitionAuditPayloadKeys)
}

// approvalAuditEvent describes an approval decision recorded on the ledger.
type approvalAuditEvent struct {
	Action     string
	Outcome    string
	ActorID    string
	TargetType string
	TargetID   string
	ApprovalID string
	Reason     string
	Payload    map[string]any
}

func (s *Store) appendApprovalAuditTx(ctx context.Context, tx pgx.Tx, orgID string, ev approvalAuditEvent) error {
	return s.appendSecurityAuditTx(ctx, tx, orgID, audit.Entry{
		Source:        audit.SourceHTTP,
		ActorType:     "user",
		ActorID:       ev.ActorID,
		Action:        ev.Action,
		ActionVersion: approvalAuditVersion,
		TargetType:    ev.TargetType,
		TargetID:      ev.TargetID,
		Outcome:       ev.Outcome,
		Reason:        ev.Reason,
		ApprovalID:    ev.ApprovalID,
	}, ev.Payload, approvalAuditPayloadKeys)
}

// appendSecurityAuditTx validates, redacts and appends one security-action
// entry using the caller's transaction. Native audit writes do not create
// actions, so this path cannot recursively trigger action auditing.
func (s *Store) appendSecurityAuditTx(ctx context.Context, tx pgx.Tx, orgID string, e audit.Entry, payload map[string]any, allowed map[string]struct{}) error {
	if err := validateSecurityAuditPayload(payload, allowed); err != nil {
		return err
	}
	e.Payload = scrubSecurityAuditPayload(payload)
	raw, err := json.Marshal(e.Payload)
	if err != nil {
		return fmt.Errorf("序列化安全动作审计 payload: %w", err)
	}
	if len(raw) > maxSecurityAuditPayloadBytes {
		return fmt.Errorf("安全动作审计 payload %d 字节超过上限 %d", len(raw), maxSecurityAuditPayloadBytes)
	}
	e.RedactionVersion = securityAuditRedaction
	if _, err := s.AppendAuditEventTx(ctx, tx, orgID, e); err != nil {
		return fmt.Errorf("写入安全动作审计: %w", err)
	}
	return nil
}

func validateSecurityAuditPayload(payload map[string]any, allowed map[string]struct{}) error {
	for key := range payload {
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("安全动作审计 payload 含未白名单字段 %q", key)
		}
	}
	return nil
}

func scrubSecurityAuditPayload(payload map[string]any) map[string]any {
	out := make(map[string]any, len(payload))
	for key, value := range payload {
		out[key] = scrubSecurityAuditValue(value)
	}
	return out
}

func scrubSecurityAuditValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if securityAuditKeySensitive(key) {
				out[key] = "[redacted]"
				continue
			}
			out[key] = scrubSecurityAuditValue(item)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if securityAuditKeySensitive(key) {
				out[key] = "[redacted]"
				continue
			}
			out[key] = item
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = scrubSecurityAuditValue(item)
		}
		return out
	default:
		return value
	}
}

func securityAuditKeySensitive(key string) bool {
	lower := strings.ToLower(key)
	for _, fragment := range sensitiveAuditKeyFragments {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}
