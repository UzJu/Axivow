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
	// 实例计数用 GROUP BY（覆盖索引 index-only scan）一次算出，实例内会话
	// 用 LATERAL + LIMIT 走 (实例键, 活动时间 DESC) 索引取 Top-N。不要再用三个
	// 窗口函数对全组织会话排序后丢弃 rn > limit 的行。
	rows, err := s.pool.Query(ctx, `
WITH instances AS (
  SELECT s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id,
         COUNT(*) AS instance_total,
         COUNT(*) FILTER (WHERE s.status = 'active') AS instance_active
  FROM agent_sessions s
  WHERE s.organization_id = $1
  GROUP BY s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id
)
SELECT o.id, o.endpoint_id, COALESCE(e.hostname, ''), COALESCE(e.status::text, 'unknown'),
       o.os_user_id, o.agent_instance_id, o.agent_product, COALESCE(o.native_session_id, ''),
       o.session_id_source, o.status, COALESCE(o.cwd, ''), COALESCE(o.transcript_path, ''),
       o.parent_session_id, o.started_at, o.ended_at, o.last_event_at, o.risk_score,
       i.instance_total, i.instance_active
FROM instances i
CROSS JOIN LATERAL (
  SELECT s.id, s.endpoint_id, s.os_user_id, s.agent_instance_id, s.agent_product,
         s.native_session_id, s.session_id_source, s.status, s.cwd, s.transcript_path,
         s.parent_session_id, s.started_at, s.ended_at, s.last_event_at, s.risk_score
  FROM agent_sessions s
  WHERE s.organization_id = $1
    AND s.endpoint_id = i.endpoint_id
    AND s.os_user_id = i.os_user_id
    AND s.agent_product = i.agent_product
    AND s.agent_instance_id = i.agent_instance_id
  ORDER BY COALESCE(s.last_event_at, s.started_at) DESC, s.id DESC
  LIMIT $2
) o
LEFT JOIN endpoints e ON e.id = o.endpoint_id
ORDER BY o.endpoint_id, o.os_user_id, o.agent_product, o.agent_instance_id,
         COALESCE(o.last_event_at, o.started_at) DESC, o.id DESC`, orgID, perInstanceLimit)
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
			&sess.ParentSessionID, &sess.StartedAt, &sess.EndedAt, &sess.LastEventAt, &sess.RiskScore,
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
	var params, evidence []byte
	err := row.Scan(&a.ID, &a.OrganizationID, &a.Type, &a.TargetType, &a.TargetID, &a.Status,
		&a.Reason, &a.IdempotencyKey, &params, &a.CreatedAt, &a.CompletedAt,
		&a.IntentHash, &a.ExpiresAt, &a.RequiredCapability, &a.DeliveredAt,
		&evidence, &a.ParentBatchID,
		&a.StateVersion, &a.CreatedByActorType, &a.CreatedByActorID, &a.UpdatedAt)
	if err != nil {
		return a, err
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &a.Parameters); err != nil {
			return a, err
		}
	}
	if len(evidence) > 0 {
		if err := json.Unmarshal(evidence, &a.ResultEvidence); err != nil {
			return a, err
		}
		if len(a.ResultEvidence) == 0 {
			a.ResultEvidence = nil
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

// CreateAction 在单个事务内写入动作与对应的审计链事件：INSERT 成功后追加
// action.<type> 审计 Entry，任一审计写入失败都会回滚动作创建（fail-closed）。
// 审计 source/actor 由 CreatedByActorType/ID 决定，缺省按 system 记录。
func (s *Store) CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return runtime.Action{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	err = tx.QueryRow(ctx, `
INSERT INTO control_actions
  (organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters,
   intent_hash, expires_at, required_capability,
   created_by_actor_type, created_by_actor_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING id`, orgID, a.Type, a.TargetType, a.TargetID, string(runtime.CanonicalActionStatus(a.Status)),
		a.Reason, a.IdempotencyKey, actionParameters(a.Parameters), a.IntentHash, a.ExpiresAt,
		a.RequiredCapability, a.CreatedByActorType, a.CreatedByActorID).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return runtime.Action{}, fmt.Errorf("重复的幂等键: %s", a.IdempotencyKey)
		}
		return runtime.Action{}, err
	}
	if err := s.appendActionCreateAuditTx(ctx, tx, orgID, actionCreateAudit{
		ActionType:         a.Type,
		TargetType:         a.TargetType,
		TargetID:           a.TargetID,
		ActionID:           id,
		Status:             string(runtime.CanonicalActionStatus(a.Status)),
		Reason:             a.Reason,
		RequiredCapability: a.RequiredCapability,
		IntentHash:         a.IntentHash,
		ActorType:          a.CreatedByActorType,
		ActorID:            a.CreatedByActorID,
	}); err != nil {
		return runtime.Action{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return runtime.Action{}, err
	}
	return s.GetAction(ctx, orgID, id)
}

func (s *Store) GetAction(ctx context.Context, orgID, actionID string) (runtime.Action, error) {
	// id 列是 uuid；伪造/损坏的 pending 标记会带来任意字符串，直接传给
	// PostgreSQL 会触发 22P02 并断开控制流。非法 ID 一律按不存在处理。
	if !isUUIDText(actionID) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	a, err := scanAction(s.pool.QueryRow(ctx, `
SELECT `+actionColumns+`
FROM control_actions WHERE organization_id = $1 AND id = $2`, orgID, actionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, err
}

// ActionByIdempotencyKey returns the action stored under an idempotency key in
// the organization. Idempotency keys are globally unique, so the organization
// scope only prevents returning another tenant's row.
func (s *Store) ActionByIdempotencyKey(ctx context.Context, orgID, key string) (runtime.Action, error) {
	if key == "" {
		return runtime.Action{}, runtime.ErrNotFound
	}
	a, err := scanAction(s.pool.QueryRow(ctx, `
SELECT `+actionColumns+`
FROM control_actions WHERE organization_id = $1 AND idempotency_key = $2`, orgID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, err
}

func (s *Store) ListActions(ctx context.Context, orgID, cursor string, limit int) ([]runtime.Action, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT ` + actionColumns + `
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

// UpdateActionStatus keeps the legacy per-report API but routes it through the
// state machine: the current status is loaded first and the transition is
// applied transactionally. It never performs an unconditional UPDATE.
//
// The read outside the transition's row lock can go stale: the delivery loop
// may mark the same action dispatched between the read and the CAS. A stale
// expectation is retried with a fresh read instead of surfacing a conflict to
// the Agent stream; a transition the state machine really rejects still fails.
func (s *Store) UpdateActionStatus(ctx context.Context, orgID, actionID string, status runtime.ActionStatus, reason string) (runtime.Action, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		current, err := s.GetAction(ctx, orgID, actionID)
		if err != nil {
			return runtime.Action{}, err
		}
		updated, err := s.TransitionAction(ctx, orgID, actionID, current.Status, status, "system", "", reason, nil)
		if err == nil {
			return updated, nil
		}
		if !errors.Is(err, runtime.ErrActionStateConflict) {
			return runtime.Action{}, err
		}
		lastErr = err
	}
	return runtime.Action{}, lastErr
}

// RecordActionEvidence merges Agent-reported progress evidence into
// result_evidence without changing the action status. It lets the console show
// in-flight stages (for example an upgrade that is downloading or applying)
// before the terminal outcome arrives. The merge keeps earlier keys so a later
// report does not erase delivered_at-style evidence written by other paths.
func (s *Store) RecordActionEvidence(ctx context.Context, orgID, actionID string, evidence map[string]any) (runtime.Action, error) {
	data, err := actionEvidenceJSON(evidence)
	if err != nil {
		return runtime.Action{}, err
	}
	if data == nil {
		return s.GetAction(ctx, orgID, actionID)
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE control_actions
SET result_evidence = COALESCE(result_evidence, '{}'::jsonb) || $3::jsonb,
    updated_at = now()
WHERE organization_id = $1 AND id = $2`, orgID, actionID, string(data))
	if err != nil {
		return runtime.Action{}, err
	}
	if tag.RowsAffected() == 0 {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return s.GetAction(ctx, orgID, actionID)
}

func (s *Store) PendingActionsForEndpoint(ctx context.Context, orgID, endpointID string) ([]runtime.Action, error) {
	// Only dispatchable states are delivered.
	//
	// The action target is resolved against this endpoint without trusting the
	// row's own claim: endpoint targets match the endpoint id, session targets
	// must resolve to a session owned by this endpoint, and agent targets must
	// resolve to an installation of this endpoint (either the target id itself or
	// the installation resolved at creation time). Every branch is
	// organization-scoped so another organization's session/agent target can
	// never be delivered here.
	rows, err := s.pool.Query(ctx, `
SELECT `+actionColumns+`
FROM control_actions a
WHERE a.organization_id = $1
  AND a.status IN ('requested', 'authorized', 'approved')
  AND (
    (a.target_type = 'endpoint' AND a.target_id = $2)
    OR (a.target_type = 'session' AND EXISTS (
        SELECT 1 FROM agent_sessions s
        WHERE s.organization_id = $1
          AND s.id::text = a.target_id
          AND s.endpoint_id::text = $2))
    OR (a.target_type = 'agent' AND EXISTS (
        SELECT 1 FROM agent_installations i
        WHERE i.organization_id = $1
          AND i.endpoint_id::text = $2
          AND (
            i.installation_id = a.target_id
            OR (
              COALESCE(a.parameters->>'agent_installation_id', '') <> ''
              AND i.installation_id = a.parameters->>'agent_installation_id'
            )
          )))
  )
ORDER BY a.created_at ASC`, orgID, endpointID)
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

// ResolveActionTarget resolves an endpoint/session/agent target to its owning
// endpoint. All lookups are organization-scoped; missing or cross-organization
// targets return runtime.ErrNotFound.
func (s *Store) ResolveActionTarget(ctx context.Context, orgID, targetType, targetID string) (runtime.ActionTarget, error) {
	switch targetType {
	case runtime.TargetTypeEndpoint:
		var id string
		err := s.pool.QueryRow(ctx, `
SELECT id::text FROM endpoints WHERE organization_id = $1 AND id::text = $2`, orgID, targetID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, runtime.ErrNotFound
		}
		if err != nil {
			return runtime.ActionTarget{}, err
		}
		return runtime.ActionTarget{TargetType: runtime.TargetTypeEndpoint, TargetID: id, EndpointID: id}, nil
	case runtime.TargetTypeSession:
		session, err := s.GetAgentSession(ctx, orgID, targetID)
		if err != nil {
			return runtime.ActionTarget{}, err
		}
		return runtime.ActionTarget{
			TargetType:      runtime.TargetTypeSession,
			TargetID:        session.ID,
			EndpointID:      session.EndpointID,
			AgentProduct:    session.AgentProduct,
			NativeSessionID: session.NativeSessionID,
		}, nil
	case runtime.TargetTypeAgent:
		var installationID, endpointID string
		err := s.pool.QueryRow(ctx, `
SELECT installation_id, endpoint_id::text
FROM agent_installations
WHERE organization_id = $1 AND installation_id = $2
LIMIT 1`, orgID, targetID).Scan(&installationID, &endpointID)
		if err == nil {
			return runtime.ActionTarget{
				TargetType:     runtime.TargetTypeAgent,
				TargetID:       targetID,
				EndpointID:     endpointID,
				InstallationID: installationID,
			}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, err
		}
		// The caller may target a product-native agent instance instead of an
		// installation id. Resolve its endpoint from the most recent session and
		// attach the endpoint's current installation for authorization.
		var product string
		err = s.pool.QueryRow(ctx, `
SELECT endpoint_id::text, agent_product
FROM agent_sessions
WHERE organization_id = $1 AND agent_instance_id = $2
ORDER BY last_event_at DESC NULLS LAST, id DESC
LIMIT 1`, orgID, targetID).Scan(&endpointID, &product)
		if errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, runtime.ErrNotFound
		}
		if err != nil {
			return runtime.ActionTarget{}, err
		}
		resolved := runtime.ActionTarget{
			TargetType:   runtime.TargetTypeAgent,
			TargetID:     targetID,
			EndpointID:   endpointID,
			AgentProduct: product,
		}
		// An endpoint without a live installation can still be the target of an
		// agent process action; authorization then falls back to the supplied id.
		if err := s.pool.QueryRow(ctx, `
SELECT installation_id FROM agent_installations
WHERE organization_id = $1 AND endpoint_id::text = $2
ORDER BY created_at DESC LIMIT 1`, orgID, endpointID).Scan(&resolved.InstallationID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return runtime.ActionTarget{}, err
		}
		return resolved, nil
	default:
		return runtime.ActionTarget{}, runtime.ErrNotFound
	}
}

// ListActionTargets expands endpoint_group/device_group membership into the
// organization's endpoints. Both target types refer to the same device group
// table; an unknown group returns runtime.ErrNotFound and an empty group returns
// an empty slice (the service rejects it explicitly).
func (s *Store) ListActionTargets(ctx context.Context, orgID, targetType, targetID string) ([]runtime.ActionTarget, error) {
	if targetType != runtime.TargetTypeEndpointGroup && targetType != runtime.TargetTypeDeviceGroup {
		return nil, runtime.ErrNotFound
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM endpoint_groups WHERE organization_id = $1 AND id::text = $2)`,
		orgID, targetID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, runtime.ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `
SELECT e.id::text
FROM endpoint_groups g
JOIN endpoints e ON e.group_id = g.id
WHERE g.organization_id = $1 AND g.id::text = $2
ORDER BY e.id`, orgID, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := make([]runtime.ActionTarget, 0, 8)
	for rows.Next() {
		var endpointID string
		if err := rows.Scan(&endpointID); err != nil {
			return nil, err
		}
		targets = append(targets, runtime.ActionTarget{
			TargetType: runtime.TargetTypeEndpoint,
			TargetID:   endpointID,
			EndpointID: endpointID,
		})
	}
	return targets, rows.Err()
}

// CreateActionBatch writes the parent batch and every child action in one
// transaction. Children carry parent_batch_id and get their own idempotency
// key and state timeline. A duplicate child key aborts the
// whole transaction so a retried batch can never create a second batch row or
// a partial set of children.
func (s *Store) CreateActionBatch(ctx context.Context, orgID string, batch runtime.ActionBatch, actions []runtime.Action) (runtime.ActionBatch, []runtime.Action, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return runtime.ActionBatch{}, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := tx.QueryRow(ctx, `
INSERT INTO control_action_batches
  (organization_id, action_type, target_type, target_count, status, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id::text, created_at`,
		orgID, batch.ActionType, batch.TargetType, batch.TargetCount, batch.Status, batch.CreatedBy,
	).Scan(&batch.ID, &batch.CreatedAt); err != nil {
		return runtime.ActionBatch{}, nil, err
	}
	batch.OrganizationID = orgID

	ids := make([]string, 0, len(actions))
	for _, action := range actions {
		var id string
		err := tx.QueryRow(ctx, `
INSERT INTO control_actions
  (organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters,
   intent_hash, expires_at, required_capability,
   created_by_actor_type, created_by_actor_id, parent_batch_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING id::text`,
			orgID, action.Type, action.TargetType, action.TargetID,
			string(runtime.CanonicalActionStatus(action.Status)), action.Reason,
			action.IdempotencyKey, actionParameters(action.Parameters), action.IntentHash,
			action.ExpiresAt, action.RequiredCapability, action.CreatedByActorType,
			action.CreatedByActorID, batch.ID,
		).Scan(&id)
		if err != nil {
			if isUniqueViolation(err) {
				return runtime.ActionBatch{}, nil, fmt.Errorf("重复的幂等键: %s", action.IdempotencyKey)
			}
			return runtime.ActionBatch{}, nil, err
		}
		if err := s.appendActionCreateAuditTx(ctx, tx, orgID, actionCreateAudit{
			ActionType:         action.Type,
			TargetType:         action.TargetType,
			TargetID:           action.TargetID,
			ActionID:           id,
			Status:             string(runtime.CanonicalActionStatus(action.Status)),
			Reason:             action.Reason,
			RequiredCapability: action.RequiredCapability,
			IntentHash:         action.IntentHash,
			ActorType:          action.CreatedByActorType,
			ActorID:            action.CreatedByActorID,
		}); err != nil {
			return runtime.ActionBatch{}, nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(ctx); err != nil {
		return runtime.ActionBatch{}, nil, err
	}

	created := make([]runtime.Action, 0, len(ids))
	for _, id := range ids {
		action, err := s.GetAction(ctx, orgID, id)
		if err != nil {
			return runtime.ActionBatch{}, nil, err
		}
		created = append(created, action)
	}
	return batch, created, nil
}

// MarkActionDelivered performs a compare-and-set from a dispatchable state to
// dispatched. Legacy rows already in "sent"/"dispatched" or any terminal state
// are left untouched (idempotent no-op).
func (s *Store) MarkActionDelivered(ctx context.Context, orgID, actionID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var targetType, targetID, status string
	var stateVersion int64
	err = tx.QueryRow(ctx, `
SELECT target_type, target_id, status, state_version
FROM control_actions
WHERE organization_id = $1 AND id = $2
FOR UPDATE`, orgID, actionID).Scan(&targetType, &targetID, &status, &stateVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != string(runtime.ActionRequested) && status != string(runtime.ActionApproved) &&
		status != string(runtime.ActionAuthorized) {
		// Already dispatched/terminal: delivery marking is idempotent.
		return tx.Commit(ctx)
	}
	newVersion := stateVersion + 1
	if _, err := tx.Exec(ctx, `
UPDATE control_actions
SET status = 'dispatched',
    delivered_at = COALESCE(delivered_at, now()),
    state_version = $3,
    updated_at = now()
WHERE organization_id = $1 AND id = $2
  AND status IN ('requested', 'approved', 'authorized')`, orgID, actionID, newVersion); err != nil {
		return err
	}
	var seq int64
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(seq), 0) + 1 FROM control_action_events WHERE action_id = $1`, actionID).Scan(&seq); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO control_action_events
  (organization_id, action_id, seq, event_type, from_status, to_status, actor_type, actor_id, reason, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		orgID, actionID, seq, runtime.ActionEventStatusTransition, status,
		string(runtime.ActionDispatched), "system", "", "delivered", "{}"); err != nil {
		return err
	}
	if err := s.appendActionTransitionAuditTx(ctx, tx, orgID, actionTransitionAudit{
		TargetType: targetType, TargetID: targetID, ActionID: actionID,
		Source: "system", ActorType: "system", Reason: "delivered",
		FromStatus: status, ToStatus: string(runtime.ActionDispatched), StateVersion: newVersion,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
