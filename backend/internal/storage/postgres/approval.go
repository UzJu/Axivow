package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const approvalRequestColumns = `id, organization_id, action_type, target_type, target_id, params_hash,
	intent_hash, requested_by, required_approvals, approver_role, status, reason, expires_at,
	decided_at, created_at, tool_context`

const approvalGrantColumns = `id, request_id, organization_id, approved_by, params_hash,
	granted_at, expires_at, consumed_at, revoked_at, reason`

const approvalGrantColumnsG = `g.id, g.request_id, g.organization_id, g.approved_by, g.params_hash,
	g.granted_at, g.expires_at, g.consumed_at, g.revoked_at, g.reason`

func scanApprovalRequest(row rowScanner) (approval.Request, error) {
	var req approval.Request
	var status string
	var toolContext []byte
	err := row.Scan(&req.ID, &req.OrganizationID, &req.Action, &req.TargetType, &req.TargetID, &req.ParamsHash,
		&req.IntentHash, &req.RequestedBy, &req.RequiredApprovals, &req.ApproverRole, &status,
		&req.Reason, &req.ExpiresAt, &req.DecidedAt, &req.CreatedAt, &toolContext)
	req.Status = approval.Status(status)
	if err != nil {
		return req, err
	}
	if len(toolContext) > 0 {
		var ctx approval.ToolContext
		if err := json.Unmarshal(toolContext, &ctx); err != nil {
			return approval.Request{}, fmt.Errorf("解析 approval tool_context: %w", err)
		}
		if ctx.PrincipalID != "" || ctx.Tool != "" {
			req.ToolContext = &ctx
		}
	}
	return req, nil
}
func scanApprovalGrant(row rowScanner) (approval.Grant, error) {
	var grant approval.Grant
	err := row.Scan(&grant.ID, &grant.RequestID, &grant.OrganizationID, &grant.ApprovedBy, &grant.ParamsHash,
		&grant.GrantedAt, &grant.ExpiresAt, &grant.ConsumedAt, &grant.RevokedAt, &grant.Reason)
	return grant, err
}
func encodeApprovalCursor(req approval.Request) string {
	return strconv.FormatInt(req.CreatedAt.UnixNano(), 10) + ":" + req.ID
}
func decodeApprovalCursor(cursor string) (time.Time, string, error) {
	raw, id, ok := strings.Cut(cursor, ":")
	if !ok || id == "" {
		return time.Time{}, "", approval.ErrInvalidCursor
	}
	nanos, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, "", approval.ErrInvalidCursor
	}
	return time.Unix(0, nanos).UTC(), id, nil
}

// CreateRequest serializes creates for the same (organization, params_hash).
func (s *Store) CreateRequest(ctx context.Context, req approval.Request) (approval.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return approval.Request{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	lockKey := req.OrganizationID + "|" + req.ParamsHash
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, lockKey); err != nil {
		return approval.Request{}, err
	}
	var existing string
	err = tx.QueryRow(ctx, `SELECT id::text FROM approval_requests WHERE organization_id = $1 AND params_hash = $2 AND status = 'pending' AND expires_at > now() LIMIT 1`,
		req.OrganizationID, req.ParamsHash).Scan(&existing)
	switch {
	case err == nil:
		return approval.Request{}, approval.ErrDuplicatePending
	case !errors.Is(err, pgx.ErrNoRows):
		return approval.Request{}, err
	}
	toolContext, err := approvalToolContextJSON(req.ToolContext)
	if err != nil {
		return approval.Request{}, err
	}
	saved, err := scanApprovalRequest(tx.QueryRow(ctx, `
INSERT INTO approval_requests (organization_id, action_type, target_type, target_id, params_hash, intent_hash, requested_by, required_approvals, approver_role, status, reason, expires_at, tool_context)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb)
RETURNING `+approvalRequestColumns,
		req.OrganizationID, req.Action, req.TargetType, req.TargetID, req.ParamsHash, req.IntentHash,
		req.RequestedBy, req.RequiredApprovals, req.ApproverRole, string(req.Status), req.Reason, req.ExpiresAt,
		toolContext))
	if err != nil {
		return approval.Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return approval.Request{}, err
	}
	saved.Grants = []approval.Grant{}
	return saved, nil
}

// EnsureToolRequest returns the pending tool request for the same tuple, or
// inserts a new one. The advisory lock serializes concurrent retries from the
// same Agent so a retry storm cannot create duplicate pending requests.
func (s *Store) EnsureToolRequest(ctx context.Context, req approval.Request) (approval.Request, bool, error) {
	if req.ToolContext == nil {
		return approval.Request{}, false, approval.ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return approval.Request{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	lockKey := strings.Join([]string{
		req.OrganizationID, req.ToolContext.PrincipalType, req.ToolContext.PrincipalID,
		req.ToolContext.Product, req.ToolContext.Tool, req.ToolContext.Action, req.ToolContext.ParamsHash,
	}, "|")
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, lockKey); err != nil {
		return approval.Request{}, false, err
	}
	existing, err := scanApprovalRequest(tx.QueryRow(ctx, `
SELECT `+approvalRequestColumns+` FROM approval_requests
WHERE organization_id = $1 AND status = 'pending' AND expires_at > now()
  AND action_type = $8 AND params_hash = $9
  AND tool_context->>'principal_type' = $2 AND tool_context->>'principal_id' = $3
  AND tool_context->>'product' = $4 AND tool_context->>'tool' = $5
  AND tool_context->>'action' = $6 AND tool_context->>'params_hash' = $7
ORDER BY created_at ASC, id ASC LIMIT 1`,
		req.OrganizationID, req.ToolContext.PrincipalType, req.ToolContext.PrincipalID,
		req.ToolContext.Product, req.ToolContext.Tool, req.ToolContext.Action, req.ToolContext.ParamsHash,
		req.Action, req.ParamsHash))
	switch {
	case err == nil:
		if err := attachGrants(ctx, tx, &existing); err != nil {
			return approval.Request{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return approval.Request{}, false, err
		}
		return existing, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return approval.Request{}, false, err
	}
	toolContext, err := approvalToolContextJSON(req.ToolContext)
	if err != nil {
		return approval.Request{}, false, err
	}
	saved, err := scanApprovalRequest(tx.QueryRow(ctx, `
INSERT INTO approval_requests (organization_id, action_type, target_type, target_id, params_hash, intent_hash, requested_by, required_approvals, approver_role, status, reason, expires_at, tool_context)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb)
RETURNING `+approvalRequestColumns,
		req.OrganizationID, req.Action, req.TargetType, req.TargetID, req.ParamsHash, req.IntentHash,
		req.RequestedBy, req.RequiredApprovals, req.ApproverRole, string(req.Status), req.Reason, req.ExpiresAt,
		toolContext))
	if err != nil {
		return approval.Request{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return approval.Request{}, false, err
	}
	saved.Grants = []approval.Grant{}
	return saved, true, nil
}

// approvalToolContextJSON encodes the optional tool context; nil contexts
// become '{}' so the NOT NULL column stays simple. A marshal failure is
// returned instead of silently dropping the approval context.
func approvalToolContextJSON(ctx *approval.ToolContext) (string, error) {
	if ctx == nil {
		return "{}", nil
	}
	data, err := json.Marshal(ctx)
	if err != nil {
		return "", fmt.Errorf("序列化 approval tool_context: %w", err)
	}
	return string(data), nil
}

// GetRequest returns one request with its grants; missing and cross-org ids are ErrNotFound.
func (s *Store) GetRequest(ctx context.Context, orgID, requestID string) (approval.Request, error) {
	req, err := scanApprovalRequest(s.pool.QueryRow(ctx,
		`SELECT `+approvalRequestColumns+` FROM approval_requests WHERE organization_id = $1 AND id = $2`, orgID, requestID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return approval.Request{}, approval.ErrNotFound
	}
	if err != nil {
		return approval.Request{}, err
	}
	grants, err := listApprovalGrants(ctx, s.pool, orgID, req.ID)
	if err != nil {
		return approval.Request{}, err
	}
	req.Grants = grants
	return req, nil
}

// ListRequests returns newest-first requests scoped to the organization.
func (s *Store) ListRequests(ctx context.Context, orgID string, filter approval.ListFilter) ([]approval.Request, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + approvalRequestColumns + ` FROM approval_requests WHERE organization_id = $1`
	args := []any{orgID}
	add := func(cond string, value any) {
		args = append(args, value)
		q += fmt.Sprintf(" AND "+cond, len(args))
	}
	if filter.Status != "" {
		// “过期”不是持久化状态：pending 且 expires_at 已过的请求仍存为 pending，
		// 列表筛选必须按时间派生，与统计口径和前端展示保持一致。
		switch filter.Status {
		case approval.StatusPending:
			q += " AND status = 'pending' AND expires_at > now()"
		case approval.StatusExpired:
			q += " AND status = 'pending' AND expires_at <= now()"
		default:
			add("status = $%d", string(filter.Status))
		}
	}
	if filter.Action != "" {
		add("action_type = $%d", filter.Action)
	}
	if filter.TargetType != "" {
		add("target_type = $%d", filter.TargetType)
	}
	if filter.TargetID != "" {
		add("target_id = $%d", filter.TargetID)
	}
	if filter.RequestedBy != "" {
		add("requested_by = $%d", filter.RequestedBy)
	}
	if filter.Cursor != "" {
		createdAt, id, err := decodeApprovalCursor(filter.Cursor)
		if err != nil {
			return nil, "", err
		}
		args = append(args, createdAt)
		atArg := len(args)
		args = append(args, id)
		idArg := len(args)
		q += fmt.Sprintf(" AND (created_at, id) < ($%d, $%d::uuid)", atArg, idArg)
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		if isInvalidUUID(err) {
			return nil, "", approval.ErrInvalidCursor
		}
		return nil, "", err
	}
	defer rows.Close()
	out := make([]approval.Request, 0, limit)
	for rows.Next() {
		req, err := scanApprovalRequest(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, req)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		next = encodeApprovalCursor(out[limit-1])
		out = out[:limit]
	}
	return out, next, nil
}

func listApprovalGrants(ctx context.Context, q approvalQuerier, orgID, requestID string) ([]approval.Grant, error) {
	rows, err := q.Query(ctx, `SELECT `+approvalGrantColumns+` FROM approval_grants WHERE organization_id = $1 AND request_id = $2 ORDER BY granted_at ASC, id ASC`,
		orgID, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []approval.Grant
	for rows.Next() {
		grant, err := scanApprovalGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, grant)
	}
	return out, rows.Err()
}

type approvalQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ApproveRequest applies one approval inside a transaction. The request row is
// locked so concurrent approvals serialize; required_approvals counts distinct
// approvers. Only an approver who already voted can repeat idempotently.
func (s *Store) ApproveRequest(ctx context.Context, orgID, requestID, approvedBy, reason string, ttl time.Duration, now time.Time) (approval.Request, approval.Grant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	req, err := scanApprovalRequest(tx.QueryRow(ctx,
		`SELECT `+approvalRequestColumns+` FROM approval_requests WHERE organization_id = $1 AND id = $2 FOR UPDATE`, orgID, requestID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return approval.Request{}, approval.Grant{}, approval.ErrNotFound
	}
	if err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	switch req.Status {
	case approval.StatusApproved:
		grant, err := scanApprovalGrant(tx.QueryRow(ctx, `SELECT `+approvalGrantColumns+` FROM approval_grants WHERE organization_id = $1 AND request_id = $2 AND approved_by = $3 ORDER BY granted_at DESC, id DESC LIMIT 1`,
			orgID, requestID, approvedBy))
		if errors.Is(err, pgx.ErrNoRows) {
			return approval.Request{}, approval.Grant{}, approval.ErrAlreadyDecided
		}
		if err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
		switch {
		case grant.ConsumedAt != nil:
			return approval.Request{}, approval.Grant{}, approval.ErrGrantConsumed
		case grant.RevokedAt != nil:
			return approval.Request{}, approval.Grant{}, approval.ErrGrantRevoked
		case !grant.ExpiresAt.After(now):
			return approval.Request{}, approval.Grant{}, approval.ErrGrantExpired
		}
		if err := attachGrants(ctx, tx, &req); err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
		return req, grant, nil
	case approval.StatusDenied, approval.StatusRevoked:
		return approval.Request{}, approval.Grant{}, approval.ErrAlreadyDecided
	case approval.StatusExpired:
		return approval.Request{}, approval.Grant{}, approval.ErrRequestExpired
	}
	if req.RequestedBy == approvedBy {
		return approval.Request{}, approval.Grant{}, approval.ErrSelfApproval
	}
	if !req.ExpiresAt.After(now) {
		if _, err := tx.Exec(ctx, `UPDATE approval_requests SET status = 'expired', decided_at = $3 WHERE organization_id = $1 AND id = $2`,
			orgID, requestID, now); err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
		return approval.Request{}, approval.Grant{}, approval.ErrRequestExpired
	}

	existing, err := scanApprovalGrant(tx.QueryRow(ctx, `SELECT `+approvalGrantColumns+` FROM approval_grants WHERE organization_id = $1 AND request_id = $2 AND approved_by = $3 ORDER BY granted_at DESC, id DESC LIMIT 1`,
		orgID, requestID, approvedBy))
	switch {
	case err == nil:
		switch {
		case existing.ConsumedAt != nil:
			return approval.Request{}, approval.Grant{}, approval.ErrGrantConsumed
		case existing.RevokedAt != nil:
			return approval.Request{}, approval.Grant{}, approval.ErrGrantRevoked
		case !existing.ExpiresAt.After(now):
			return approval.Request{}, approval.Grant{}, approval.ErrGrantExpired
		default:
			if err := attachGrants(ctx, tx, &req); err != nil {
				return approval.Request{}, approval.Grant{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return approval.Request{}, approval.Grant{}, err
			}
			return req, existing, nil
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return approval.Request{}, approval.Grant{}, err
	}

	var approvals int
	if err := tx.QueryRow(ctx, `SELECT COUNT(DISTINCT approved_by) FROM approval_grants WHERE organization_id = $1 AND request_id = $2`,
		orgID, requestID).Scan(&approvals); err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	grant, err := scanApprovalGrant(tx.QueryRow(ctx, `
INSERT INTO approval_grants (request_id, organization_id, approved_by, params_hash, granted_at, expires_at, reason)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+approvalGrantColumns,
		requestID, orgID, approvedBy, req.ParamsHash, now, now.Add(ttl), reason))
	if err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	final := approvals+1 >= req.RequiredApprovals
	if final {
		if _, err := tx.Exec(ctx, `UPDATE approval_requests SET status = 'approved', decided_at = $3 WHERE organization_id = $1 AND id = $2`,
			orgID, requestID, now); err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
		req.Status = approval.StatusApproved
		decided := now
		req.DecidedAt = &decided
		// The grant that completed the request is the one the action must
		// reference; activating inside this transaction means an approval can
		// never be persisted without its linked action moving to approved.
		if err := s.activateApprovalActions(ctx, tx, orgID, requestID, grant.ID, approvedBy); err != nil {
			return approval.Request{}, approval.Grant{}, err
		}
	}
	// 审批决策与审计同事务：审计失败时 grant、请求状态和动作激活全部回滚。
	if err := s.appendApprovalAuditTx(ctx, tx, orgID, approvalAuditEvent{
		Action:     "approval.approved",
		Outcome:    audit.OutcomeApproved,
		ActorID:    approvedBy,
		TargetType: "approval_request",
		TargetID:   requestID,
		ApprovalID: grant.ID,
		Reason:     reason,
		Payload: map[string]any{
			"request_id":         requestID,
			"grant_id":           grant.ID,
			"required_approvals": req.RequiredApprovals,
			"approvals":          approvals + 1,
			"final":              final,
		},
	}); err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	if err := attachGrants(ctx, tx, &req); err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return approval.Request{}, approval.Grant{}, err
	}
	return req, grant, nil
}

// activateApprovalActions moves every action waiting on this approval request
// from pending_approval to approved inside the approval transaction. The action
// references the grant that completed the request, bumps state_version and
// appends the immutable status_transition event. A request without a linked
// action is valid (approvals can stand alone); any activation failure must
// abort the surrounding transaction so approval and action never diverge.
func (s *Store) activateApprovalActions(ctx context.Context, tx pgx.Tx, orgID, requestID, grantID, approvedBy string) error {
	rows, err := tx.Query(ctx, `
SELECT id::text, target_type, target_id
FROM control_actions
WHERE organization_id = $1 AND approval_request_id = $2 AND status = 'pending_approval'
ORDER BY id
FOR UPDATE`, orgID, requestID)
	if err != nil {
		return err
	}
	type activatedAction struct {
		id         string
		targetType string
		targetID   string
	}
	actions := make([]activatedAction, 0, 1)
	for rows.Next() {
		var action activatedAction
		if err := rows.Scan(&action.id, &action.targetType, &action.targetID); err != nil {
			rows.Close()
			return err
		}
		actions = append(actions, action)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(actions) == 0 {
		return nil
	}
	payload, err := json.Marshal(map[string]string{"grant_id": grantID, "request_id": requestID})
	if err != nil {
		return err
	}
	for _, action := range actions {
		var stateVersion int64
		err := tx.QueryRow(ctx, `
UPDATE control_actions
SET status = 'approved',
    approval_grant_id = $3,
    state_version = state_version + 1,
    updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'pending_approval'
RETURNING state_version`, orgID, action.id, grantID).Scan(&stateVersion)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: 审批激活动作 %s CAS 未命中", runtime.ErrActionStateConflict, action.id)
		}
		if err != nil {
			return err
		}
		var seq int64
		if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(seq), 0) + 1 FROM control_action_events WHERE action_id = $1`, action.id).Scan(&seq); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO control_action_events
  (organization_id, action_id, seq, event_type, from_status, to_status, actor_type, actor_id, reason, payload)
VALUES ($1, $2, $3, $4, $5, $6, 'user', $7, 'approval_granted', $8)`,
			orgID, action.id, seq, runtime.ActionEventStatusTransition,
			string(runtime.ActionPendingApproval), string(runtime.ActionApproved), approvedBy, string(payload)); err != nil {
			return err
		}
		if err := s.appendActionTransitionAuditTx(ctx, tx, orgID, actionTransitionAudit{
			TargetType:   action.targetType,
			TargetID:     action.targetID,
			ActionID:     action.id,
			ApprovalID:   grantID,
			ActorType:    "user",
			ActorID:      approvedBy,
			Reason:       "approval_granted",
			FromStatus:   string(runtime.ActionPendingApproval),
			ToStatus:     string(runtime.ActionApproved),
			StateVersion: stateVersion,
			Evidence:     map[string]any{"grant_id": grantID, "request_id": requestID},
		}); err != nil {
			return err
		}
	}
	return nil
}

func attachGrants(ctx context.Context, q approvalQuerier, req *approval.Request) error {
	grants, err := listApprovalGrants(ctx, q, req.OrganizationID, req.ID)
	if err != nil {
		return err
	}
	req.Grants = grants
	return nil
}

// DenyRequest transitions a pending request to denied; repeated deny is idempotent.
func (s *Store) DenyRequest(ctx context.Context, orgID, requestID, decidedBy, reason string, now time.Time) (approval.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return approval.Request{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	req, err := scanApprovalRequest(tx.QueryRow(ctx,
		`SELECT `+approvalRequestColumns+` FROM approval_requests WHERE organization_id = $1 AND id = $2 FOR UPDATE`, orgID, requestID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return approval.Request{}, approval.ErrNotFound
	}
	if err != nil {
		return approval.Request{}, err
	}
	switch req.Status {
	case approval.StatusDenied:
		if err := attachGrants(ctx, tx, &req); err != nil {
			return approval.Request{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return approval.Request{}, err
		}
		return req, nil
	case approval.StatusApproved, approval.StatusRevoked:
		return approval.Request{}, approval.ErrAlreadyDecided
	case approval.StatusExpired:
		return approval.Request{}, approval.ErrRequestExpired
	}
	if !req.ExpiresAt.After(now) {
		if _, err := tx.Exec(ctx, `UPDATE approval_requests SET status = 'expired', decided_at = $3 WHERE organization_id = $1 AND id = $2`,
			orgID, requestID, now); err != nil {
			return approval.Request{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return approval.Request{}, err
		}
		return approval.Request{}, approval.ErrRequestExpired
	}
	if _, err := tx.Exec(ctx, `UPDATE approval_requests SET status = 'denied', reason = $3, decided_at = $4 WHERE organization_id = $1 AND id = $2`,
		orgID, requestID, reason, now); err != nil {
		return approval.Request{}, err
	}
	req.Status = approval.StatusDenied
	req.Reason = reason
	decided := now
	req.DecidedAt = &decided
	if err := attachGrants(ctx, tx, &req); err != nil {
		return approval.Request{}, err
	}
	if err := s.appendApprovalAuditTx(ctx, tx, orgID, approvalAuditEvent{
		Action:     "approval.denied",
		Outcome:    audit.OutcomeDenied,
		ActorID:    decidedBy,
		TargetType: "approval_request",
		TargetID:   requestID,
		ApprovalID: requestID,
		Reason:     reason,
		Payload: map[string]any{
			"request_id":         requestID,
			"required_approvals": req.RequiredApprovals,
			"approvals":          len(req.Grants),
		},
	}); err != nil {
		return approval.Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return approval.Request{}, err
	}
	return req, nil
}

func (s *Store) GetGrant(ctx context.Context, orgID, grantID string) (approval.Grant, error) {
	grant, err := scanApprovalGrant(s.pool.QueryRow(ctx,
		`SELECT `+approvalGrantColumns+` FROM approval_grants WHERE organization_id = $1 AND id = $2`, orgID, grantID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return approval.Grant{}, approval.ErrNotFound
	}
	return grant, err
}

// RevokeGrant revokes a live grant and marks the request revoked when it had the last live grant.
func (s *Store) RevokeGrant(ctx context.Context, orgID, grantID, revokedBy, reason string, now time.Time) (approval.Grant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return approval.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var grant approval.Grant
	var requestStatus string
	err = tx.QueryRow(ctx, `SELECT `+approvalGrantColumnsG+`, r.status FROM approval_grants g JOIN approval_requests r ON r.id = g.request_id AND r.organization_id = g.organization_id WHERE g.organization_id = $1 AND g.id = $2 FOR UPDATE OF g, r`,
		orgID, grantID).Scan(
		&grant.ID, &grant.RequestID, &grant.OrganizationID, &grant.ApprovedBy, &grant.ParamsHash,
		&grant.GrantedAt, &grant.ExpiresAt, &grant.ConsumedAt, &grant.RevokedAt, &grant.Reason, &requestStatus)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return approval.Grant{}, approval.ErrNotFound
	}
	if err != nil {
		return approval.Grant{}, err
	}
	switch {
	case grant.ConsumedAt != nil:
		return approval.Grant{}, approval.ErrGrantConsumed
	case grant.RevokedAt != nil:
		if err := tx.Commit(ctx); err != nil {
			return approval.Grant{}, err
		}
		return grant, nil
	case !grant.ExpiresAt.After(now):
		return approval.Grant{}, approval.ErrGrantExpired
	}
	updated, err := scanApprovalGrant(tx.QueryRow(ctx, `UPDATE approval_grants SET revoked_at = $3, reason = $4 WHERE organization_id = $1 AND id = $2 RETURNING `+approvalGrantColumns,
		orgID, grantID, now, reason))
	if err != nil {
		return approval.Grant{}, err
	}
	requestRevoked := false
	if requestStatus == string(approval.StatusApproved) {
		var othersLive bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM approval_grants WHERE organization_id = $1 AND request_id = $2 AND id <> $3 AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at > $4)`,
			orgID, grant.RequestID, grantID, now).Scan(&othersLive); err != nil {
			return approval.Grant{}, err
		}
		if !othersLive {
			if _, err := tx.Exec(ctx, `UPDATE approval_requests SET status = 'revoked', decided_at = $3 WHERE organization_id = $1 AND id = $2 AND status = 'approved'`,
				orgID, grant.RequestID, now); err != nil {
				return approval.Grant{}, err
			}
			requestRevoked = true
		}
	}
	// 撤销与审计同事务；actor 是实际执行撤销的审批人，不是 grant 的原审批人。
	if err := s.appendApprovalAuditTx(ctx, tx, orgID, approvalAuditEvent{
		Action:     "approval.revoked",
		Outcome:    audit.OutcomeDenied,
		ActorID:    revokedBy,
		TargetType: "approval_grant",
		TargetID:   grantID,
		ApprovalID: grantID,
		Reason:     reason,
		Payload: map[string]any{
			"request_id":      grant.RequestID,
			"grant_id":        grantID,
			"request_revoked": requestRevoked,
		},
	}); err != nil {
		return approval.Grant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return approval.Grant{}, err
	}
	return updated, nil
}

// ConsumeGrant performs the single-use compare-and-set. Only a live, unexpired
// grant whose params_hash matches and whose request is approved can be consumed.
func (s *Store) ConsumeGrant(ctx context.Context, orgID, grantID, paramsHash string) (approval.Grant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return approval.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	updated, err := scanApprovalGrant(tx.QueryRow(ctx, `
UPDATE approval_grants g SET consumed_at = now()
WHERE g.organization_id = $1 AND g.id = $2 AND g.consumed_at IS NULL AND g.revoked_at IS NULL AND g.expires_at > now() AND g.params_hash = $3
  AND EXISTS (SELECT 1 FROM approval_requests r WHERE r.id = g.request_id AND r.organization_id = g.organization_id AND r.status = 'approved')
RETURNING `+approvalGrantColumns, orgID, grantID, paramsHash))
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return approval.Grant{}, err
		}
		return updated, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) && !isInvalidUUID(err) {
		return approval.Grant{}, err
	}

	var consumedAt, revokedAt *time.Time
	var live bool
	var boundHash, requestStatus string
	err = tx.QueryRow(ctx, `SELECT g.consumed_at, g.revoked_at, g.expires_at > now(), g.params_hash, r.status FROM approval_grants g JOIN approval_requests r ON r.id = g.request_id AND r.organization_id = g.organization_id WHERE g.organization_id = $1 AND g.id = $2`,
		orgID, grantID).Scan(
		&consumedAt, &revokedAt, &live, &boundHash, &requestStatus)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return approval.Grant{}, approval.ErrNotFound
	}
	if err != nil {
		return approval.Grant{}, err
	}
	switch {
	case consumedAt != nil:
		return approval.Grant{}, approval.ErrGrantConsumed
	case revokedAt != nil:
		return approval.Grant{}, approval.ErrGrantRevoked
	case !live:
		return approval.Grant{}, approval.ErrGrantExpired
	case boundHash != paramsHash:
		return approval.Grant{}, approval.ErrParamsMismatch
	case requestStatus != string(approval.StatusApproved):
		return approval.Grant{}, approval.ErrGrantInvalid
	default:
		// The row satisfied every predicate above; a concurrent transaction
		// must have changed it after the UPDATE, so report a consumed grant.
		return approval.Grant{}, approval.ErrGrantConsumed
	}
}
