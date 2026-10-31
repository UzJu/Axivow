package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func scanSession(row rowScanner) (runtime.Session, error) {
	var s runtime.Session
	err := row.Scan(&s.ID, &s.OrganizationID, &s.EndpointID, &s.OSUserID, &s.AgentInstanceID, &s.AgentProduct,
		&s.NativeSessionID, &s.SessionIDSource, &s.Status, &s.Cwd, &s.TranscriptPath, &s.ParentSessionID,
		&s.StartedAt, &s.EndedAt, &s.LastEventAt)
	return s, err
}

func (s *Store) ListSessions(ctx context.Context, orgID, cursor string, limit int, filter runtime.SessionFilter) ([]runtime.Session, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product,
       native_session_id, session_id_source, status, cwd, transcript_path, parent_session_id,
       started_at, ended_at, last_event_at
FROM agent_sessions WHERE organization_id = $1`
	args := []any{orgID}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		q += fmt.Sprintf(` AND endpoint_id = $%d`, len(args))
	}
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		q += fmt.Sprintf(` AND agent_product = $%d`, len(args))
	}
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		q += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []runtime.Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) GetAgentSession(ctx context.Context, orgID, sessionID string) (runtime.Session, error) {
	sess, err := scanSession(s.pool.QueryRow(ctx, `
SELECT id, organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product,
       native_session_id, session_id_source, status, cwd, transcript_path, parent_session_id,
       started_at, ended_at, last_event_at
FROM agent_sessions WHERE organization_id = $1 AND id = $2`, orgID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Session{}, runtime.ErrNotFound
	}
	return sess, err
}

func scanAction(row rowScanner) (runtime.Action, error) {
	var a runtime.Action
	err := row.Scan(&a.ID, &a.OrganizationID, &a.Type, &a.TargetType, &a.TargetID, &a.Status, &a.Reason, &a.IdempotencyKey, &a.CreatedAt, &a.CompletedAt)
	return a, err
}

func (s *Store) IngestEvents(ctx context.Context, orgID string, events []runtime.Event) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	inserted := 0
	for _, e := range events {
		tag, err := tx.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, event_id, sequence, agent_product, surface, native_event_name, normalized_fields, native_payload_json, observed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (installation_id, event_id) DO NOTHING`,
			orgID, e.InstallationID, e.EndpointID, e.EventID, e.Sequence, e.AgentProduct, e.Surface,
			e.NativeEventName, e.NormalizedJSON, e.NativePayload, e.ObservedAt)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() > 0 {
			inserted++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return inserted, nil
}

func (s *Store) CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
INSERT INTO control_actions (organization_id, type, target_type, target_id, status, reason, idempotency_key)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id`,
		orgID, a.Type, a.TargetType, a.TargetID, string(a.Status), a.Reason, a.IdempotencyKey).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return runtime.Action{}, fmt.Errorf("重复的幂等键: %s", a.IdempotencyKey)
		}
		return runtime.Action{}, err
	}
	return s.GetAction(ctx, orgID, id)
}

func (s *Store) GetAction(ctx context.Context, orgID, actionID string) (runtime.Action, error) {
	a, err := scanAction(s.pool.QueryRow(ctx, `
SELECT id, organization_id, type, target_type, target_id, status, reason, idempotency_key, created_at, completed_at
FROM control_actions WHERE organization_id = $1 AND id = $2`, orgID, actionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, err
}

func (s *Store) ListActions(ctx context.Context, orgID, cursor string, limit int) ([]runtime.Action, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, organization_id, type, target_type, target_id, status, reason, idempotency_key, created_at, completed_at
FROM control_actions WHERE organization_id = $1`
	args := []any{orgID}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []runtime.Action
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) UpdateActionStatus(ctx context.Context, orgID, actionID string, status runtime.ActionStatus, reason string) (runtime.Action, error) {
	tag, err := s.pool.Exec(ctx, `
UPDATE control_actions SET status = $1, reason = $2, completed_at = CASE WHEN $3 THEN now() ELSE completed_at END
WHERE organization_id = $4 AND id = $5`,
		string(status), reason, status == runtime.ActionSucceeded || status == runtime.ActionFailed || status == runtime.ActionUnsupported || status == runtime.ActionRecovered, orgID, actionID)
	if err != nil {
		return runtime.Action{}, err
	}
	if tag.RowsAffected() == 0 {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return s.GetAction(ctx, orgID, actionID)
}
