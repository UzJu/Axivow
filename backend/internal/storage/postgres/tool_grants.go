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

	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

const toolGrantColumns = `id, organization_id, principal_type, principal_id, product, tool_pattern,
	allowed_actions, effect, resource_scope, constraints, source, params_hash, approval_request_id,
	expires_at, revoked_at, created_by, created_at`

func scanToolGrant(row rowScanner) (toolgrant.Grant, error) {
	var grant toolgrant.Grant
	var principalType, effect, source string
	var actions []string
	var scopeJSON, constraintsJSON []byte
	var approvalRequestID *string
	err := row.Scan(&grant.ID, &grant.OrganizationID, &principalType, &grant.Principal.ID, &grant.Product,
		&grant.ToolPattern, &actions, &effect, &scopeJSON, &constraintsJSON, &source,
		&grant.ParamsHash, &approvalRequestID, &grant.ExpiresAt, &grant.RevokedAt, &grant.CreatedBy, &grant.CreatedAt)
	if err != nil {
		return toolgrant.Grant{}, err
	}
	if approvalRequestID != nil {
		grant.ApprovalRequestID = *approvalRequestID
	}
	grant.Principal.Type = toolgrant.PrincipalType(principalType)
	grant.Effect = toolgrant.GrantEffect(effect)
	grant.Source = toolgrant.Source(source)
	grant.AllowedActions = make([]toolgrant.Action, 0, len(actions))
	for _, action := range actions {
		grant.AllowedActions = append(grant.AllowedActions, toolgrant.Action(action))
	}
	if len(scopeJSON) > 0 {
		if err := json.Unmarshal(scopeJSON, &grant.ResourceScope); err != nil {
			return toolgrant.Grant{}, fmt.Errorf("解析 tool grant resource_scope: %w", err)
		}
	}
	if len(constraintsJSON) > 0 {
		if err := json.Unmarshal(constraintsJSON, &grant.Constraints); err != nil {
			return toolgrant.Grant{}, fmt.Errorf("解析 tool grant constraints: %w", err)
		}
	}
	return grant, nil
}

func toolGrantActions(actions []toolgrant.Action) []string {
	out := make([]string, 0, len(actions))
	for _, action := range actions {
		out = append(out, string(action))
	}
	return out
}

func toolGrantJSON(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("序列化 tool grant: %w", err)
	}
	return data, nil
}

func encodeToolGrantCursor(grant toolgrant.Grant) string {
	return strconv.FormatInt(grant.CreatedAt.UnixNano(), 10) + ":" + grant.ID
}

func decodeToolGrantCursor(cursor string) (time.Time, string, error) {
	raw, id, ok := strings.Cut(cursor, ":")
	if !ok || id == "" {
		return time.Time{}, "", toolgrant.ErrInvalidCursor
	}
	nanos, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, "", toolgrant.ErrInvalidCursor
	}
	return time.Unix(0, nanos).UTC(), id, nil
}

// CreateToolGrant inserts a grant, returning an existing identical active grant
// instead of creating a duplicate. A transaction advisory lock serializes
// concurrent creates for the same principal/product/pattern tuple.
func (s *Store) CreateToolGrant(ctx context.Context, grant toolgrant.Grant) (toolgrant.Grant, error) {
	scopeJSON, err := toolGrantJSON(grant.ResourceScope)
	if err != nil {
		return toolgrant.Grant{}, err
	}
	constraintsJSON, err := toolGrantJSON(grant.Constraints)
	if err != nil {
		return toolgrant.Grant{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return toolgrant.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey := strings.Join([]string{
		grant.OrganizationID, string(grant.Principal.Type), grant.Principal.ID,
		grant.Product, grant.ToolPattern, string(grant.Effect), string(grant.Source),
	}, "|")
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, lockKey); err != nil {
		return toolgrant.Grant{}, err
	}
	existing, err := scanToolGrant(tx.QueryRow(ctx, `
SELECT `+toolGrantColumns+` FROM tool_grants
WHERE organization_id = $1 AND principal_type = $2 AND principal_id = $3 AND product = $4
  AND tool_pattern = $5 AND effect = $6 AND source = $7
  AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
  AND allowed_actions = $8 AND resource_scope = $9::jsonb AND constraints = $10::jsonb
  AND params_hash = $11 AND approval_request_id IS NOT DISTINCT FROM $12::uuid
ORDER BY created_at DESC, id DESC LIMIT 1`,
		grant.OrganizationID, string(grant.Principal.Type), grant.Principal.ID, grant.Product,
		grant.ToolPattern, string(grant.Effect), string(grant.Source),
		toolGrantActions(grant.AllowedActions), string(scopeJSON), string(constraintsJSON),
		grant.ParamsHash, toolGrantApprovalRequestID(grant.ApprovalRequestID)))
	switch {
	case err == nil:
		if err := tx.Commit(ctx); err != nil {
			return toolgrant.Grant{}, err
		}
		return existing, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return toolgrant.Grant{}, err
	}
	saved, err := scanToolGrant(tx.QueryRow(ctx, `
INSERT INTO tool_grants
  (organization_id, principal_type, principal_id, product, tool_pattern, allowed_actions,
   effect, resource_scope, constraints, source, params_hash, approval_request_id, expires_at, created_by, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, $10, $11, $12::uuid, $13, $14, $15)
RETURNING `+toolGrantColumns,
		grant.OrganizationID, string(grant.Principal.Type), grant.Principal.ID, grant.Product,
		grant.ToolPattern, toolGrantActions(grant.AllowedActions), string(grant.Effect),
		string(scopeJSON), string(constraintsJSON), string(grant.Source), grant.ParamsHash,
		toolGrantApprovalRequestID(grant.ApprovalRequestID), grant.ExpiresAt,
		grant.CreatedBy, grant.CreatedAt))
	if err != nil {
		return toolgrant.Grant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return toolgrant.Grant{}, err
	}
	return saved, nil
}

// toolGrantApprovalRequestID converts an empty approval id to NULL so the uuid
// column accepts policy grants without an approval reference.
func toolGrantApprovalRequestID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// GetToolGrant returns one organization-scoped grant. Missing and cross-org ids
// are ErrNotFound.
func (s *Store) GetToolGrant(ctx context.Context, orgID, grantID string) (toolgrant.Grant, error) {
	grant, err := scanToolGrant(s.pool.QueryRow(ctx,
		`SELECT `+toolGrantColumns+` FROM tool_grants WHERE organization_id = $1 AND id = $2`, orgID, grantID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return toolgrant.Grant{}, toolgrant.ErrNotFound
	}
	if err != nil {
		return toolgrant.Grant{}, err
	}
	return grant, nil
}

// ListToolGrants returns newest-first grants scoped to the organization.
func (s *Store) ListToolGrants(ctx context.Context, orgID string, filter toolgrant.ListFilter) ([]toolgrant.Grant, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + toolGrantColumns + ` FROM tool_grants WHERE organization_id = $1`
	args := []any{orgID}
	add := func(cond string, value any) {
		args = append(args, value)
		q += fmt.Sprintf(" AND "+cond, len(args))
	}
	if filter.PrincipalType != "" {
		add("principal_type = $%d", string(filter.PrincipalType))
	}
	if filter.PrincipalID != "" {
		add("principal_id = $%d", filter.PrincipalID)
	}
	if filter.Product != "" {
		add("product = $%d", filter.Product)
	}
	if filter.ToolPattern != "" {
		add("tool_pattern = $%d", filter.ToolPattern)
	}
	if filter.Source != "" {
		add("source = $%d", string(filter.Source))
	}
	if filter.ActiveOnly {
		q += " AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())"
	}
	if filter.Cursor != "" {
		createdAt, id, err := decodeToolGrantCursor(filter.Cursor)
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
			return nil, "", toolgrant.ErrInvalidCursor
		}
		return nil, "", err
	}
	defer rows.Close()
	out := make([]toolgrant.Grant, 0, limit)
	for rows.Next() {
		grant, err := scanToolGrant(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		next = encodeToolGrantCursor(out[limit-1])
		out = out[:limit]
	}
	return out, next, nil
}

// RevokeToolGrant revokes a grant inside a transaction. Repeating a revoke is
// idempotent; revoking an expired grant is a conflict and leaves it unchanged.
func (s *Store) RevokeToolGrant(ctx context.Context, orgID, grantID string, now time.Time) (toolgrant.Grant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return toolgrant.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	grant, err := scanToolGrant(tx.QueryRow(ctx,
		`SELECT `+toolGrantColumns+` FROM tool_grants WHERE organization_id = $1 AND id = $2 FOR UPDATE`, orgID, grantID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return toolgrant.Grant{}, toolgrant.ErrNotFound
	}
	if err != nil {
		return toolgrant.Grant{}, err
	}
	if grant.RevokedAt != nil {
		if err := tx.Commit(ctx); err != nil {
			return toolgrant.Grant{}, err
		}
		return grant, nil
	}
	if grant.ExpiresAt != nil && !grant.ExpiresAt.After(now) {
		return toolgrant.Grant{}, toolgrant.ErrGrantExpired
	}
	revoked, err := scanToolGrant(tx.QueryRow(ctx, `
UPDATE tool_grants SET revoked_at = $3
WHERE organization_id = $1 AND id = $2
RETURNING `+toolGrantColumns, orgID, grantID, now))
	if err != nil {
		return toolgrant.Grant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return toolgrant.Grant{}, err
	}
	return revoked, nil
}

// ListToolGrantsForPrincipal returns every grant for the principal and product,
// including expired and revoked rows, so Authorize can report a precise reason.
// Tool-pattern matching happens in the domain layer.
func (s *Store) ListToolGrantsForPrincipal(ctx context.Context, orgID string, principal toolgrant.Principal, product string) ([]toolgrant.Grant, error) {
	rows, err := s.pool.Query(ctx, `
SELECT `+toolGrantColumns+` FROM tool_grants
WHERE organization_id = $1 AND principal_type = $2 AND principal_id = $3 AND product = $4
ORDER BY created_at DESC, id DESC`, orgID, string(principal.Type), principal.ID, product)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]toolgrant.Grant, 0)
	for rows.Next() {
		grant, err := scanToolGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, grant)
	}
	return out, rows.Err()
}
