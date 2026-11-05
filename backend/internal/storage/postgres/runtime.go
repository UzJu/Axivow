package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
	q := `SELECT id, organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product,
       native_session_id, session_id_source, status, cwd, transcript_path, parent_session_id,
       started_at, ended_at, last_event_at,
       COALESCE((SELECT MAX(j.risk_score) FROM runtime_judgments j
                 WHERE j.session_id = agent_sessions.id::text
                   AND j.verdict IN ('malicious','suspicious')), 0)
FROM agent_sessions WHERE organization_id = $1`
	args := []any{orgID}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		q += fmt.Sprintf(` AND endpoint_id = $%d`, len(args))
	}
	if filter.OSUserID != "" {
		args = append(args, filter.OSUserID)
		q += fmt.Sprintf(` AND os_user_id = $%d`, len(args))
	}
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		q += fmt.Sprintf(` AND agent_product = $%d`, len(args))
	}
	if filter.AgentInstanceID != "" {
		args = append(args, filter.AgentInstanceID)
		q += fmt.Sprintf(` AND agent_instance_id = $%d`, len(args))
	}
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		if filter.Status == runtime.SessionActive {
			// resumed 表示恢复后仍在进行，筛选“进行中”必须包含它。
			q += fmt.Sprintf(` AND status IN ($%d, 'resumed')`, len(args))
		} else {
			q += fmt.Sprintf(` AND status = $%d`, len(args))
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
			q += fmt.Sprintf(` AND (COALESCE(last_event_at, started_at), id) < ($%d, $%d)`, len(args)-1, len(args))
		}
		args = append(args, limit+1)
		q += fmt.Sprintf(` ORDER BY COALESCE(last_event_at, started_at) DESC, id DESC LIMIT $%d`, len(args))
	} else {
		if cursor != "" {
			args = append(args, cursor)
			q += fmt.Sprintf(` AND id > $%d`, len(args))
		}
		args = append(args, limit+1)
		q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))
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
SELECT id, organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product,
       native_session_id, session_id_source, status, cwd, transcript_path, parent_session_id,
       started_at, ended_at, last_event_at,
       COALESCE((SELECT MAX(j.risk_score) FROM runtime_judgments j
                 WHERE j.session_id = agent_sessions.id::text
                   AND j.verdict IN ('malicious','suspicious')), 0)
FROM agent_sessions WHERE organization_id = $1 AND id = $2`, orgID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Session{}, runtime.ErrNotFound
	}
	return sess, err
}

// SessionTree groups sessions for the terminal-first console. Counts cover
// every session in the organization while only the most recent
// perInstanceLimit sessions are returned per agent instance.
func (s *Store) SessionTree(ctx context.Context, orgID string, perInstanceLimit int) (runtime.SessionTree, error) {
	if perInstanceLimit <= 0 {
		perInstanceLimit = 20
	}
	if perInstanceLimit > 100 {
		perInstanceLimit = 100
	}
	agentRisks, err := s.agentRiskCounts(ctx, orgID)
	if err != nil {
		return runtime.SessionTree{}, err
	}
	coverageGaps, err := s.coverageGapCounts(ctx, orgID)
	if err != nil {
		return runtime.SessionTree{}, err
	}
	rows, err := s.pool.Query(ctx, `
WITH ordered AS (
  SELECT s.*,
    COUNT(*) OVER (PARTITION BY s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id) AS instance_total,
    COUNT(*) FILTER (WHERE s.status = 'active') OVER (
      PARTITION BY s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id
    ) AS instance_active,
    ROW_NUMBER() OVER (
      PARTITION BY s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id
      ORDER BY COALESCE(s.last_event_at, s.started_at) DESC, s.id DESC
    ) AS rn
  FROM agent_sessions s
  WHERE s.organization_id = $1
)
SELECT o.id, o.endpoint_id, COALESCE(e.hostname, ''), COALESCE(e.status::text, 'unknown'),
       o.os_user_id, o.agent_instance_id, o.agent_product, COALESCE(o.native_session_id, ''),
       o.session_id_source, o.status, COALESCE(o.cwd, ''), COALESCE(o.transcript_path, ''),
       o.parent_session_id, o.started_at, o.ended_at, o.last_event_at,
       o.instance_total, o.instance_active
FROM ordered o
LEFT JOIN endpoints e ON e.id = o.endpoint_id
WHERE o.rn <= $2
ORDER BY o.endpoint_id, o.os_user_id, o.agent_product, o.agent_instance_id, o.rn`, orgID, perInstanceLimit)
	if err != nil {
		return runtime.SessionTree{}, err
	}
	defer rows.Close()

	type agentNode struct {
		data    runtime.SessionTreeAgent
		session int
	}
	type userNode struct {
		data       runtime.SessionTreeUser
		agentOrder []string
		agents     map[string]*agentNode
	}
	type endpointNode struct {
		data      runtime.SessionTreeEndpoint
		userOrder []string
		users     map[string]*userNode
	}

	endpointNodes := map[string]*endpointNode{}
	userNodes := map[string]*userNode{}
	agentNodes := map[string]*agentNode{}

	for rows.Next() {
		var sess runtime.Session
		var endpointID, hostname, endpointStatus string
		var instanceTotal, instanceActive int64
		if err := rows.Scan(
			&sess.ID, &sess.EndpointID, &hostname, &endpointStatus,
			&sess.OSUserID, &sess.AgentInstanceID, &sess.AgentProduct, &sess.NativeSessionID,
			&sess.SessionIDSource, &sess.Status, &sess.Cwd, &sess.TranscriptPath,
			&sess.ParentSessionID, &sess.StartedAt, &sess.EndedAt, &sess.LastEventAt,
			&instanceTotal, &instanceActive,
		); err != nil {
			return runtime.SessionTree{}, err
		}
		endpointID = sess.EndpointID

		ep := endpointNodes[endpointID]
		if ep == nil {
			ep = &endpointNode{
				data: runtime.SessionTreeEndpoint{
					EndpointID:       endpointID,
					Hostname:         hostname,
					Status:           endpointStatus,
					CoverageGapCount: coverageGaps[endpointID],
				},
				users: map[string]*userNode{},
			}
			endpointNodes[endpointID] = ep
		}

		userKey := endpointID + "\x00" + sess.OSUserID
		user := userNodes[userKey]
		if user == nil {
			user = &userNode{
				data:   runtime.SessionTreeUser{OSUserID: sess.OSUserID},
				agents: map[string]*agentNode{},
			}
			userNodes[userKey] = user
			ep.userOrder = append(ep.userOrder, userKey)
			ep.users[userKey] = user
		}

		agentKey := userKey + "\x00" + sess.AgentProduct + "\x00" + sess.AgentInstanceID
		agent := agentNodes[agentKey]
		if agent == nil {
			risk := agentRisks[endpointID+"\x00"+sess.AgentProduct+"\x00"+sess.AgentInstanceID]
			agent = &agentNode{
				data: runtime.SessionTreeAgent{
					AgentProduct:    sess.AgentProduct,
					AgentInstanceID: sess.AgentInstanceID,
					SessionCount:    int(instanceTotal),
					ActiveCount:     int(instanceActive),
					RiskCount:       risk.Risk,
					BlockedCount:    risk.Blocked,
				},
			}
			agentNodes[agentKey] = agent
			user.agentOrder = append(user.agentOrder, agentKey)
			user.agents[agentKey] = agent
		}
		agent.data.Sessions = append(agent.data.Sessions, sess)
	}
	if err := rows.Err(); err != nil {
		return runtime.SessionTree{}, err
	}

	tree := runtime.SessionTree{
		Endpoints:   make([]runtime.SessionTreeEndpoint, 0, len(endpointNodes)),
		GeneratedAt: time.Now().UTC(),
	}
	for _, ep := range endpointNodes {
		ep.data.Users = make([]runtime.SessionTreeUser, 0, len(ep.userOrder))
		for _, userKey := range ep.userOrder {
			user := ep.users[userKey]
			user.data.Agents = make([]runtime.SessionTreeAgent, 0, len(user.agentOrder))
			for _, agentKey := range user.agentOrder {
				agent := user.agents[agentKey]
				user.data.SessionCount += agent.data.SessionCount
				user.data.ActiveCount += agent.data.ActiveCount
				ep.data.RiskCount += agent.data.RiskCount
				ep.data.BlockedCount += agent.data.BlockedCount
				user.data.Agents = append(user.data.Agents, agent.data)
			}
			sort.SliceStable(user.data.Agents, func(i, j int) bool {
				return user.data.Agents[i].SessionCount > user.data.Agents[j].SessionCount
			})
			ep.data.SessionCount += user.data.SessionCount
			ep.data.ActiveCount += user.data.ActiveCount
			ep.data.Users = append(ep.data.Users, user.data)
		}
		sort.SliceStable(ep.data.Users, func(i, j int) bool {
			return ep.data.Users[i].SessionCount > ep.data.Users[j].SessionCount
		})
		tree.TotalSessions += ep.data.SessionCount
		tree.ActiveSessions += ep.data.ActiveCount
		tree.RiskCount += ep.data.RiskCount
		tree.BlockedCount += ep.data.BlockedCount
		tree.Endpoints = append(tree.Endpoints, ep.data)
	}
	sort.SliceStable(tree.Endpoints, func(i, j int) bool {
		if tree.Endpoints[i].SessionCount != tree.Endpoints[j].SessionCount {
			return tree.Endpoints[i].SessionCount > tree.Endpoints[j].SessionCount
		}
		return tree.Endpoints[i].Hostname < tree.Endpoints[j].Hostname
	})
	return tree, nil
}

func scanAction(row rowScanner) (runtime.Action, error) {
	var a runtime.Action
	var params []byte
	err := row.Scan(&a.ID, &a.OrganizationID, &a.Type, &a.TargetType, &a.TargetID, &a.Status, &a.Reason, &a.IdempotencyKey, &params, &a.CreatedAt, &a.CompletedAt)
	if err != nil {
		return a, err
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &a.Parameters); err != nil {
			return a, err
		}
	}
	return a, nil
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

// SessionEventsByNative resolves a product-native session to the internal
// agent_sessions id and returns its stored event window. It is used by the
// synchronous judge, where the current event has not been ingested yet.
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
	return s.SessionEvents(ctx, orgID, sessionID)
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
	if limit > 200 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2
ORDER BY observed_at DESC, sequence DESC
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

func (s *Store) CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
INSERT INTO control_actions (organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id`, orgID, a.Type, a.TargetType, a.TargetID, string(a.Status), a.Reason, a.IdempotencyKey, actionParameters(a.Parameters)).Scan(&id)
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
SELECT id, organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters, created_at, completed_at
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
	q := `SELECT id, organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters, created_at, completed_at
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
SELECT id, organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters, created_at, completed_at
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

// actionParameters serializes scrubbed command parameters. Nil is stored as an
// empty object so every action row has a stable shape.
func actionParameters(values map[string]string) []byte {
	if len(values) == 0 {
		return []byte("{}")
	}
	data, err := json.Marshal(values)
	if err != nil {
		return []byte("{}")
	}
	return data
}
