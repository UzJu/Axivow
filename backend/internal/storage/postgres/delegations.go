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

	"github.com/UzJu/Axivow/backend/internal/authorization"
)

const delegationColumns = `id, organization_id, parent_agent_id, child_agent_id, product,
	allowed_actions, resource_scope, max_ttl_seconds, parent_delegation_id, created_by,
	created_at, expires_at, revoked_at`

func scanDelegation(row rowScanner) (authorization.Delegation, error) {
	var delegation authorization.Delegation
	var actions []string
	var scopeJSON []byte
	var maxTTLSeconds int
	var parentDelegationID *string
	err := row.Scan(&delegation.ID, &delegation.OrganizationID, &delegation.ParentAgentID,
		&delegation.ChildAgentID, &delegation.Product, &actions, &scopeJSON, &maxTTLSeconds,
		&parentDelegationID, &delegation.CreatedBy, &delegation.CreatedAt,
		&delegation.ExpiresAt, &delegation.RevokedAt)
	if err != nil {
		return authorization.Delegation{}, err
	}
	if parentDelegationID != nil {
		delegation.ParentDelegationID = *parentDelegationID
	}
	delegation.AllowedActions = make([]authorization.DelegatedAction, 0, len(actions))
	for _, action := range actions {
		delegation.AllowedActions = append(delegation.AllowedActions, authorization.DelegatedAction(action))
	}
	delegation.MaxTTL = time.Duration(maxTTLSeconds) * time.Second
	if len(scopeJSON) > 0 {
		if err := json.Unmarshal(scopeJSON, &delegation.ResourceScope); err != nil {
			return authorization.Delegation{}, fmt.Errorf("解析 agent delegation resource_scope: %w", err)
		}
	}
	return delegation, nil
}

func delegationActions(actions []authorization.DelegatedAction) []string {
	out := make([]string, 0, len(actions))
	for _, action := range actions {
		out = append(out, string(action))
	}
	return out
}

func delegationScopeJSON(scope authorization.DelegationScope) ([]byte, error) {
	data, err := json.Marshal(scope)
	if err != nil {
		return nil, fmt.Errorf("序列化 agent delegation resource_scope: %w", err)
	}
	return data, nil
}

func delegationParentID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func encodeDelegationCursor(delegation authorization.Delegation) string {
	return strconv.FormatInt(delegation.CreatedAt.UnixNano(), 10) + ":" + delegation.ID
}

func decodeDelegationCursor(cursor string) (time.Time, string, error) {
	raw, id, ok := strings.Cut(cursor, ":")
	if !ok || id == "" {
		return time.Time{}, "", authorization.ErrDelegationInvalidCursor
	}
	nanos, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, "", authorization.ErrDelegationInvalidCursor
	}
	return time.Unix(0, nanos).UTC(), id, nil
}

// CreateDelegation inserts a delegation, returning an existing identical active
// record instead of creating a duplicate. A transaction advisory lock
// serializes concurrent creates for the same organization/parent/child tuple.
func (s *Store) CreateDelegation(ctx context.Context, delegation authorization.Delegation) (authorization.Delegation, error) {
	scopeJSON, err := delegationScopeJSON(delegation.ResourceScope)
	if err != nil {
		return authorization.Delegation{}, err
	}
	maxTTLSeconds := int(delegation.MaxTTL / time.Second)
	if maxTTLSeconds <= 0 {
		return authorization.Delegation{}, fmt.Errorf("%w: max_ttl 必须大于 0", authorization.ErrDelegationInvalid)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return authorization.Delegation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey := strings.Join([]string{
		delegation.OrganizationID, delegation.ParentAgentID, delegation.ChildAgentID,
	}, "|")
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, lockKey); err != nil {
		return authorization.Delegation{}, err
	}
	existing, err := scanDelegation(tx.QueryRow(ctx, `
SELECT `+delegationColumns+` FROM agent_delegations
WHERE organization_id = $1 AND parent_agent_id = $2 AND child_agent_id = $3 AND product = $4
  AND allowed_actions = $5 AND resource_scope = $6::jsonb
  AND parent_delegation_id IS NOT DISTINCT FROM $7::uuid
  AND revoked_at IS NULL AND expires_at > now()
ORDER BY created_at DESC, id DESC LIMIT 1`,
		delegation.OrganizationID, delegation.ParentAgentID, delegation.ChildAgentID, delegation.Product,
		delegationActions(delegation.AllowedActions), string(scopeJSON),
		delegationParentID(delegation.ParentDelegationID)))
	switch {
	case err == nil:
		if err := tx.Commit(ctx); err != nil {
			return authorization.Delegation{}, err
		}
		return existing, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return authorization.Delegation{}, err
	}
	saved, err := scanDelegation(tx.QueryRow(ctx, `
INSERT INTO agent_delegations
  (organization_id, parent_agent_id, child_agent_id, product, allowed_actions, resource_scope,
   max_ttl_seconds, parent_delegation_id, created_by, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8::uuid, $9, $10, $11)
RETURNING `+delegationColumns,
		delegation.OrganizationID, delegation.ParentAgentID, delegation.ChildAgentID, delegation.Product,
		delegationActions(delegation.AllowedActions), string(scopeJSON), maxTTLSeconds,
		delegationParentID(delegation.ParentDelegationID), delegation.CreatedBy,
		delegation.CreatedAt, delegation.ExpiresAt))
	if err != nil {
		return authorization.Delegation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return authorization.Delegation{}, err
	}
	return saved, nil
}

// GetDelegation returns one organization-scoped delegation. Missing and
// cross-org ids are ErrDelegationNotFound.
func (s *Store) GetDelegation(ctx context.Context, orgID, delegationID string) (authorization.Delegation, error) {
	delegation, err := scanDelegation(s.pool.QueryRow(ctx,
		`SELECT `+delegationColumns+` FROM agent_delegations WHERE organization_id = $1 AND id = $2`,
		orgID, delegationID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return authorization.Delegation{}, authorization.ErrDelegationNotFound
	}
	if err != nil {
		return authorization.Delegation{}, err
	}
	return delegation, nil
}

// ListDelegations returns newest-first delegations scoped to the organization.
func (s *Store) ListDelegations(ctx context.Context, orgID string, filter authorization.DelegationListFilter) ([]authorization.Delegation, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + delegationColumns + ` FROM agent_delegations WHERE organization_id = $1`
	args := []any{orgID}
	add := func(cond string, value any) {
		args = append(args, value)
		q += fmt.Sprintf(" AND "+cond, len(args))
	}
	if filter.ParentAgentID != "" {
		add("parent_agent_id = $%d", filter.ParentAgentID)
	}
	if filter.ChildAgentID != "" {
		add("child_agent_id = $%d", filter.ChildAgentID)
	}
	if filter.Product != "" {
		add("product = $%d", filter.Product)
	}
	if filter.ActiveOnly {
		q += " AND revoked_at IS NULL AND expires_at > now()"
	}
	if filter.Cursor != "" {
		createdAt, id, err := decodeDelegationCursor(filter.Cursor)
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
			return nil, "", authorization.ErrDelegationInvalidCursor
		}
		return nil, "", err
	}
	defer rows.Close()
	out := make([]authorization.Delegation, 0, limit)
	for rows.Next() {
		delegation, err := scanDelegation(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, delegation)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		next = encodeDelegationCursor(out[limit-1])
		out = out[:limit]
	}
	return out, next, nil
}

// RevokeDelegation revokes a delegation inside a transaction. Repeating a
// revoke is idempotent; revoking an expired (not yet revoked) delegation is a
// conflict and leaves it unchanged.
func (s *Store) RevokeDelegation(ctx context.Context, orgID, delegationID string, now time.Time) (authorization.Delegation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return authorization.Delegation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	delegation, err := scanDelegation(tx.QueryRow(ctx,
		`SELECT `+delegationColumns+` FROM agent_delegations WHERE organization_id = $1 AND id = $2 FOR UPDATE`,
		orgID, delegationID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return authorization.Delegation{}, authorization.ErrDelegationNotFound
	}
	if err != nil {
		return authorization.Delegation{}, err
	}
	if delegation.RevokedAt != nil {
		if err := tx.Commit(ctx); err != nil {
			return authorization.Delegation{}, err
		}
		return delegation, nil
	}
	if !delegation.ExpiresAt.After(now) {
		return authorization.Delegation{}, authorization.ErrDelegationExpired
	}
	revoked, err := scanDelegation(tx.QueryRow(ctx, `
UPDATE agent_delegations SET revoked_at = $3
WHERE organization_id = $1 AND id = $2
RETURNING `+delegationColumns, orgID, delegationID, now))
	if err != nil {
		return authorization.Delegation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return authorization.Delegation{}, err
	}
	return revoked, nil
}
