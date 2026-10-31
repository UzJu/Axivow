package postgres

import (
	"context"
	"encoding/json"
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
		var sessionID *string
		if e.NativeSessionID != "" {
			status := "active"
			if e.NativeEventName == "SessionEnd" {
				status = "ended"
			}
			var sid string
			if err := tx.QueryRow(ctx, `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id, session_id_source, status, started_at, last_event_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
ON CONFLICT (endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
DO UPDATE SET
  last_event_at = GREATEST(COALESCE(agent_sessions.last_event_at, EXCLUDED.last_event_at), EXCLUDED.last_event_at),
  status = CASE WHEN EXCLUDED.status = 'ended' THEN 'ended' ELSE agent_sessions.status END,
  ended_at = CASE WHEN EXCLUDED.status = 'ended' THEN now() ELSE agent_sessions.ended_at END
RETURNING id`,
				orgID, e.EndpointID, e.OSUserID, e.AgentInstanceID, e.AgentProduct,
				e.NativeSessionID, sessionSource(e.SessionIDSource), status, e.ObservedAt).Scan(&sid); err != nil {
				return 0, err
			}
			sessionID = &sid
		}

		tag, err := tx.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence, agent_product, surface, native_event_name, native_agent_id, native_tool_id, normalized_fields, native_payload_json, observed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (installation_id, event_id) DO NOTHING`,
			orgID, e.InstallationID, e.EndpointID, sessionID, e.EventID, e.Sequence, e.AgentProduct, e.Surface,
			e.NativeEventName, nullableText(e.NativeAgentID), nullableText(e.NativeToolID), e.NormalizedJSON, e.NativePayload, e.ObservedAt)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		inserted++
		if sessionID != nil && e.SessionRunID != "" {
			if err := upsertSessionRun(ctx, tx, orgID, *sessionID, e); err != nil {
				return 0, err
			}
		}
		s.recordDecision(ctx, tx, orgID, sessionID, e)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return inserted, nil
}

// upsertSessionRun records a run boundary and closes runs when the session
// ends. A new SessionStart supersedes older still-open runs for the same
// session; duplicate event ids never reach this point because the caller
// checks RowsAffected.
func upsertSessionRun(ctx context.Context, tx pgx.Tx, orgID, sessionID string, e runtime.Event) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM session_runs WHERE session_id = $1 AND run_id = $2)`,
		sessionID, e.SessionRunID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		// A newly observed run id is a new boundary (start/resume/fork/compact):
		// close any still-open runs before inserting it.
		if _, err := tx.Exec(ctx, `
UPDATE session_runs SET ended_at = $2, status = 'superseded'
WHERE session_id = $1 AND ended_at IS NULL`,
			sessionID, e.ObservedAt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO session_runs (organization_id, session_id, run_id, started_at, status)
VALUES ($1, $2, $3, $4, 'active')
ON CONFLICT (session_id, run_id)
DO UPDATE SET started_at = LEAST(session_runs.started_at, EXCLUDED.started_at)`,
		orgID, sessionID, e.SessionRunID, e.ObservedAt); err != nil {
		return err
	}
	if e.NativeEventName == "SessionEnd" {
		if _, err := tx.Exec(ctx, `
UPDATE session_runs SET ended_at = $2, status = 'ended'
WHERE session_id = $1 AND ended_at IS NULL`, sessionID, e.ObservedAt); err != nil {
			return err
		}
	}
	return nil
}

// SessionRuns returns the run boundaries for one session in start order.
func (s *Store) SessionRuns(ctx context.Context, orgID, sessionID string) ([]runtime.SessionRun, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, run_id, status, started_at, ended_at, COALESCE(parent_run_id, ''), COALESCE(reason, '')
FROM session_runs
WHERE organization_id = $1 AND session_id = $2
ORDER BY started_at, run_id`, orgID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.SessionRun
	for rows.Next() {
		var r runtime.SessionRun
		if err := rows.Scan(&r.ID, &r.RunID, &r.Status, &r.StartedAt, &r.EndedAt, &r.ParentRunID, &r.Reason); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EndpointEvents returns the most recent events for one endpoint, optionally
// filtered by native event name. Used by the endpoint detail view for OS probe
// evidence (process/socket/file) and other runtime observations.
func (s *Store) EndpointEvents(ctx context.Context, orgID, endpointID, nativeEventName string, limit int) ([]runtime.StoredEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
SELECT event_id, sequence, agent_product, surface, native_event_name,
       COALESCE(native_agent_id, ''), COALESCE(native_tool_id, ''),
       normalized_fields, native_payload_json, observed_at
FROM runtime_events
WHERE organization_id = $1 AND endpoint_id = $2
  AND ($3 = '' OR native_event_name = $3)
ORDER BY observed_at DESC
LIMIT $4`, orgID, endpointID, nativeEventName, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.StoredEvent
	for rows.Next() {
		var e runtime.StoredEvent
		var normalized, payload []byte
		if err := rows.Scan(&e.EventID, &e.Sequence, &e.AgentProduct, &e.Surface,
			&e.NativeEventName, &e.NativeAgentID, &e.NativeToolID, &normalized, &payload, &e.ObservedAt); err != nil {
			return nil, err
		}
		e.Normalized = normalized
		e.NativePayload = payload
		out = append(out, e)
	}
	return out, rows.Err()
}

func sessionSource(source string) string {
	if source == "synthetic" {
		return "synthetic"
	}
	return "native"
}

// nullableText stores empty product-native identifiers as SQL NULL, matching
// "not provided" rather than an empty string.
func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// decisionEventName is the agent-reported policy decision event name. Decisions
// travel inside the shared RuntimeEvent envelope (extension area) so the
// frozen protobuf contract does not need a new message.
const decisionEventName = "AxivowPolicyDecision"

// recordDecision persists a policy decision carried by a decision event.
func (s *Store) recordDecision(ctx context.Context, tx pgx.Tx, orgID string, sessionID *string, e runtime.Event) {
	if e.NativeEventName != decisionEventName || len(e.NormalizedJSON) == 0 {
		return
	}
	var d struct {
		Action          string `json:"action"`
		RuleID          string `json:"rule_id"`
		PolicyID        string `json:"policy_id"`
		PolicyVersion   string `json:"policy_version"`
		ControlPoint    string `json:"control_point"`
		Reason          string `json:"reason"`
		ExecutionStatus string `json:"execution_status"`
		TargetEventID   string `json:"target_event_id"`
	}
	if err := json.Unmarshal(e.NormalizedJSON, &d); err != nil || d.Action == "" {
		return
	}
	target := d.TargetEventID
	if target == "" {
		target = e.EventID
	}
	_, _ = tx.Exec(ctx, `
INSERT INTO policy_decisions
  (organization_id, session_id, event_id, policy_id, policy_version, rule_id, action, control_point, reason, execution_status, observed_at)
VALUES ($1, $2, $3, NULLIF($4, '')::uuid, $5, $6, $7, $8, $9, $10, $11)`,
		orgID, sessionID, target, d.PolicyID, d.PolicyVersion, d.RuleID, d.Action, d.ControlPoint, d.Reason, d.ExecutionStatus, e.ObservedAt)
}

func (s *Store) SessionEvents(ctx context.Context, orgID, sessionID string) ([]runtime.StoredEvent, error) {
	rows, err := s.pool.Query(ctx, `
SELECT event_id, sequence, agent_product, surface, native_event_name,
       COALESCE(native_agent_id, ''), COALESCE(native_tool_id, ''),
       normalized_fields, native_payload_json, observed_at
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2
ORDER BY observed_at ASC, sequence ASC`, orgID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.StoredEvent
	for rows.Next() {
		var e runtime.StoredEvent
		var normalized, payload []byte
		if err := rows.Scan(&e.EventID, &e.Sequence, &e.AgentProduct, &e.Surface, &e.NativeEventName, &e.NativeAgentID, &e.NativeToolID, &normalized, &payload, &e.ObservedAt); err != nil {
			return nil, err
		}
		e.Normalized = normalized
		e.NativePayload = payload
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) SessionDecisions(ctx context.Context, orgID, sessionID string) ([]runtime.Decision, error) {
	rows, err := s.pool.Query(ctx, `
SELECT event_id, COALESCE(policy_id::text, ''), policy_version, rule_id, action, control_point, reason, execution_status, observed_at
FROM policy_decisions
WHERE organization_id = $1 AND session_id = $2
ORDER BY observed_at ASC`, orgID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.Decision
	for rows.Next() {
		var d runtime.Decision
		if err := rows.Scan(&d.EventID, &d.PolicyID, &d.PolicyVersion, &d.RuleID, &d.Action, &d.ControlPoint, &d.Reason, &d.ExecutionStatus, &d.ObservedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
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
	terminal := status == runtime.ActionSucceeded || status == runtime.ActionFailed ||
		status == runtime.ActionUnsupported || status == runtime.ActionRecovered ||
		status == runtime.ActionRolledBack || status == runtime.ActionExpired
	tag, err := s.pool.Exec(ctx, `
UPDATE control_actions SET status = $1, reason = $2, completed_at = CASE WHEN $3 THEN now() ELSE completed_at END
WHERE organization_id = $4 AND id = $5`,
		string(status), reason, terminal, orgID, actionID)
	if err != nil {
		return runtime.Action{}, err
	}
	if tag.RowsAffected() == 0 {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return s.GetAction(ctx, orgID, actionID)
}

func (s *Store) PendingActionsForEndpoint(ctx context.Context, orgID, endpointID string) ([]runtime.Action, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, organization_id, type, target_type, target_id, status, reason, idempotency_key, created_at, completed_at
FROM control_actions
WHERE organization_id = $1 AND target_type = 'endpoint' AND target_id = $2
  AND status IN ('requested', 'authorized')
ORDER BY created_at ASC`, orgID, endpointID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.Action
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) MarkActionDelivered(ctx context.Context, orgID, actionID string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE control_actions SET status = 'sent'
WHERE organization_id = $1 AND id = $2 AND status IN ('requested', 'authorized')`, orgID, actionID)
	return err
}
