package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func scanSession(row rowScanner) (runtime.Session, error) {
	var s runtime.Session
	err := row.Scan(&s.ID, &s.OrganizationID, &s.EndpointID, &s.OSUserID, &s.AgentInstanceID, &s.AgentProduct,
		&s.NativeSessionID, &s.SessionIDSource, &s.Status, &s.Cwd, &s.TranscriptPath, &s.ParentSessionID,
		&s.StartedAt, &s.EndedAt, &s.LastEventAt, &s.RiskScore)
	return s, err
}

func (s *Store) ListSessions(ctx context.Context, orgID, cursor string, limit int, filter runtime.SessionFilter) ([]runtime.Session, string, error) {
	if limit <= 0 {
		limit = 50
	}
	// 风险分在研判写入时固化到 agent_sessions.risk_score（恶意/可疑取最高），
	// 列表直接读列，不再逐个会话探测 runtime_judgments。
	q := `SELECT s.id, s.organization_id, s.endpoint_id, s.os_user_id, s.agent_instance_id, s.agent_product,
       s.native_session_id, s.session_id_source, s.status, s.cwd, s.transcript_path, s.parent_session_id,
       s.started_at, s.ended_at, s.last_event_at, s.risk_score
FROM agent_sessions s
WHERE s.organization_id = $1`
	args := []any{orgID}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		q += fmt.Sprintf(` AND s.endpoint_id = $%d`, len(args))
	}
	if filter.OSUserID != "" {
		args = append(args, filter.OSUserID)
		q += fmt.Sprintf(` AND s.os_user_id = $%d`, len(args))
	}
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		q += fmt.Sprintf(` AND s.agent_product = $%d`, len(args))
	}
	if filter.AgentInstanceID != "" {
		args = append(args, filter.AgentInstanceID)
		q += fmt.Sprintf(` AND s.agent_instance_id = $%d`, len(args))
	}
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		if filter.Status == runtime.SessionActive {
			// resumed 表示恢复后仍在进行，筛选“进行中”必须包含它。
			q += fmt.Sprintf(` AND s.status IN ($%d, 'resumed')`, len(args))
		} else {
			q += fmt.Sprintf(` AND s.status = $%d`, len(args))
		}
	}
	if filter.OrderRecent {
		if cursor != "" {
			sortAt, err := s.sessionSortKey(ctx, orgID, cursor)
			if err != nil {
				return nil, "", err
			}
			args = append(args, sortAt, cursor)
			// keyset：返回严格早于游标 (ts, id) 的行，避免 offset 漂移。
			q += fmt.Sprintf(` AND (COALESCE(s.last_event_at, s.started_at), s.id) < ($%d, $%d)`, len(args)-1, len(args))
		}
		args = append(args, limit+1)
		q += fmt.Sprintf(` ORDER BY COALESCE(s.last_event_at, s.started_at) DESC, s.id DESC LIMIT $%d`, len(args))
	} else {
		if cursor != "" {
			args = append(args, cursor)
			q += fmt.Sprintf(` AND s.id > $%d`, len(args))
		}
		args = append(args, limit+1)
		q += fmt.Sprintf(` ORDER BY s.id ASC LIMIT $%d`, len(args))
	}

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
SELECT s.id, s.organization_id, s.endpoint_id, s.os_user_id, s.agent_instance_id, s.agent_product,
       s.native_session_id, s.session_id_source, s.status, s.cwd, s.transcript_path, s.parent_session_id,
       s.started_at, s.ended_at, s.last_event_at, s.risk_score
FROM agent_sessions s
WHERE s.organization_id = $1 AND s.id = $2`, orgID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Session{}, runtime.ErrNotFound
	}
	return sess, err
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
// evidence (process/socket/file) and other runtime observations. Probe evidence
// lives in the bounded endpoint_probe_events table, so the hot runtime_events
// table is only scanned for non-probe event names.
func (s *Store) EndpointEvents(ctx context.Context, orgID, endpointID, nativeEventName string, limit int) ([]runtime.StoredEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if nativeEventName == probeEventName {
		return s.endpointProbeEvents(ctx, orgID, endpointID, limit)
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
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
		event, err := scanStoredEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

func sessionSource(source string) string {
	if source == "synthetic" {
		return "synthetic"
	}
	return "native"
}

// decisionEventName is the agent-reported policy decision event name. Decisions
// travel inside the shared RuntimeEvent envelope (extension area) so the
// frozen protobuf contract does not need a new message.
const decisionEventName = "AxivowPolicyDecision"

// recordDecision persists a policy decision carried by a decision event.
func (s *Store) recordDecision(ctx context.Context, tx pgx.Tx, orgID string, sessionID *string, e runtime.Event) error {
	if e.NativeEventName != decisionEventName || len(e.NormalizedJSON) == 0 {
		return nil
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
		return nil
	}
	target := d.TargetEventID
	if target == "" {
		target = e.EventID
	}
	// The decision row carries its own observed_at; clamp it like the event row
	// so a far-future timestamp cannot skew audits or retention windows.
	observed := clampObservedAt(e.ObservedAt, time.Now())
	if _, err := tx.Exec(ctx, `
INSERT INTO policy_decisions
  (organization_id, session_id, event_id, policy_id, policy_version, rule_id, action, control_point, reason, execution_status, observed_at)
VALUES ($1, $2, $3, NULLIF($4, '')::uuid, $5, $6, $7, $8, $9, $10, $11)`,
		orgID, sessionID, target, d.PolicyID, d.PolicyVersion, d.RuleID, d.Action, d.ControlPoint, d.Reason, d.ExecutionStatus, observed); err != nil {
		return fmt.Errorf("写入策略决定证据: %w", err)
	}
	return nil
}

// syncJudgeEventWindow bounds the history the synchronous judge loads for a
// product-native session. The request carries its own small window, so a long
// session must not be read in full on the gRPC path; the current event is
// merged in by the caller and is never truncated by this bound.
const syncJudgeEventWindow = 600

// SessionEventsByNative resolves a product-native session to the internal
// agent_sessions id and returns its bounded recent event window (ascending
// timeline order). It is used by the synchronous judge, where the current event
// has not been ingested yet.
func (s *Store) SessionEventsByNative(ctx context.Context, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID string) ([]runtime.StoredEvent, error) {
	if nativeSessionID == "" {
		return nil, nil
	}
	var sessionID string
	err := s.pool.QueryRow(ctx, `
SELECT id FROM agent_sessions
WHERE organization_id = $1 AND endpoint_id = $2 AND os_user_id = $3
  AND agent_instance_id = $4 AND agent_product = $5 AND native_session_id = $6
ORDER BY last_event_at DESC
LIMIT 1`, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.SessionEventsRecent(ctx, orgID, sessionID, syncJudgeEventWindow)
}

func (s *Store) SessionEvents(ctx context.Context, orgID, sessionID string) ([]runtime.StoredEvent, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2
ORDER BY observed_at ASC, sequence ASC, id ASC`, orgID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.StoredEvent
	for rows.Next() {
		event, err := scanStoredEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// SessionEventsRecent returns at most limit of the newest events for a session,
// then restores them to ascending timeline order. Memory paths use this instead
// of loading the full session event window.
func (s *Store) SessionEventsRecent(ctx context.Context, orgID, sessionID string, limit int) ([]runtime.StoredEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 600 {
		// Full semantic passes use a 600-event window; the limit is a safety
		// bound, not the detection budget. Per-pass fact selection happens
		// after extraction so a prompt or current event is never cut here.
		limit = 600
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2
ORDER BY observed_at DESC, sequence DESC, id DESC
LIMIT $3`, orgID, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]runtime.StoredEvent, 0, limit)
	for rows.Next() {
		event, err := scanStoredEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (s *Store) SessionEvent(ctx context.Context, orgID, sessionID, eventID string) (runtime.StoredEvent, error) {
	event, err := scanStoredEvent(s.pool.QueryRow(ctx, `
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2 AND event_id = $3`, orgID, sessionID, eventID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.StoredEvent{}, runtime.ErrNotFound
	}
	return event, err
}

// SessionEventsAfter returns events strictly after the given timeline cursor.
// It is the legacy two-column form; new callers use SessionEventsAfterCursor.
// The limit cap matches the conversation projection window (2000 events).
func (s *Store) SessionEventsAfter(ctx context.Context, orgID, sessionID string, afterObservedAt time.Time, afterSequence int64, limit int) ([]runtime.StoredEvent, error) {
	return s.SessionEventsAfterCursor(ctx, orgID, sessionID, afterObservedAt, afterSequence, "", limit)
}

// SessionEventsAfterCursor reads events by the stable full order
// (observed_at, sequence, id). observed_at + sequence alone is not unique across
// installations, so the primary key breaks ties deterministically.
func (s *Store) SessionEventsAfterCursor(ctx context.Context, orgID, sessionID string, afterObservedAt time.Time, afterSequence int64, afterID string, limit int) ([]runtime.StoredEvent, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	var observedAt any
	if afterObservedAt.IsZero() {
		observedAt = time.Unix(0, 0).UTC()
	} else {
		observedAt = afterObservedAt
	}
	// 旧游标只有 (observed_at, sequence)：用两列严格大于，避免把锚点行本身
	// 当成“之后的事件”。新游标额外带主键，三列全序去重。
	where := "AND (observed_at, sequence) > ($3, $4)"
	args := []any{orgID, sessionID, observedAt, afterSequence}
	limitPlaceholder := 5
	if afterID != "" {
		where = "AND (observed_at, sequence, id) > ($3, $4, $5::uuid)"
		args = append(args, afterID)
		limitPlaceholder = 6
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2
  %s
ORDER BY observed_at ASC, sequence ASC, id ASC
LIMIT $%d`, where, limitPlaceholder), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.StoredEvent
	for rows.Next() {
		event, err := scanStoredEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// SessionCursorAnchorExists reports whether the cursor's anchor row is still
// present in this session. Retention cleanup makes an old cursor unusable: the
// stream must ask the client for a full re-query instead of silently skipping
// the gap.
func (s *Store) SessionCursorAnchorExists(ctx context.Context, orgID, sessionID string, afterObservedAt time.Time, afterSequence int64, afterID string) (bool, error) {
	if afterID == "" {
		return true, nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM runtime_events
  WHERE organization_id = $1 AND session_id = $2
    AND observed_at = $3 AND sequence = $4 AND id = $5::uuid
)`, orgID, sessionID, afterObservedAt, afterSequence, afterID).Scan(&exists)
	if isInvalidUUID(err) {
		return false, runtime.ErrInvalidCursor
	}
	return exists, err
}

func scanStoredEvent(row rowScanner) (runtime.StoredEvent, error) {
	var e runtime.StoredEvent
	var normalized, payload, coverage []byte
	if err := row.Scan(
		&e.StorageID, &e.EventID, &e.Sequence, &e.AgentProduct, &e.ProductVersion, &e.AdapterVersion,
		&e.Surface, &e.NativeEventName, &e.NativeSchemaVersion, &e.SessionRunID,
		&e.NativeAgentID, &e.NativeToolID, &coverage, &normalized, &payload, &e.ObservedAt,
		&e.AssetID, &e.AssetVersionID, &e.AssetLinkSource,
	); err != nil {
		return runtime.StoredEvent{}, err
	}
	e.Normalized = normalized
	e.NativePayload = payload
	e.FieldCoverage = coverage
	return e, nil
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
