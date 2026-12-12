package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// sessionActivitySQL is the as_of snapshot activity key. It is computed from
// events observed at or before the snapshot, falling back to started_at, so a
// session receiving new events after as_of keeps its place in the page.
const sessionActivitySQL = "COALESCE(snap.activity_at, s.started_at)"

// sessionActivitySnapshotSQL builds the lateral snapshot aggregate. The
// argument is the placeholder index for as_of. Activity spans every internal
// row of the native session: Hook and Mods can split one conversation across
// rows that differ only in os_user_id/agent_instance_id.
var sessionActivitySnapshotSQL = `LEFT JOIN LATERAL (
	SELECT MAX(ev.observed_at) AS activity_at
	FROM agent_sessions sib
	JOIN runtime_events ev ON ev.organization_id = sib.organization_id AND ev.session_id = sib.id
	WHERE sib.organization_id = s.organization_id
	  AND ev.observed_at <= $%d
	  AND ` + sessionSiblingScopeSQL("sib", "s") + `
) snap ON TRUE`

// sessionActivityLatestSQL is the unbounded variant used only for the
// has_newer banner, where the question is whether anything happened after the
// snapshot.
var sessionActivityLatestSQL = `LEFT JOIN LATERAL (
	SELECT MAX(ev.observed_at) AS activity_at
	FROM agent_sessions sib
	JOIN runtime_events ev ON ev.organization_id = sib.organization_id AND ev.session_id = sib.id
	WHERE sib.organization_id = s.organization_id
	  AND ` + sessionSiblingScopeSQL("sib", "s") + `
) snap ON TRUE`

// sessionSiblingScopeSQL matches every internal row that belongs to the same
// native conversation as canonical. Synthetic rows and rows without a native
// id only match themselves. os_user_id/agent_instance_id are deliberately not
// part of the scope: Hook and Mods may derive different values for one native
// session.
func sessionSiblingScopeSQL(sib, canonical string) string {
	return fmt.Sprintf(`(
	%s.id = %s.id
	OR (%s.organization_id = %s.organization_id
	    AND COALESCE(%s.native_session_id, '') <> ''
	    AND COALESCE(%s.native_session_id, '') <> ''
	    AND %s.session_id_source <> 'synthetic'
	    AND %s.session_id_source <> 'synthetic'
	    AND %s.endpoint_id = %s.endpoint_id
	    AND %s.agent_product = %s.agent_product
	    AND %s.native_session_id = %s.native_session_id)
)`, sib, canonical,
		sib, canonical,
		sib, canonical,
		sib, canonical,
		sib, canonical,
		sib, canonical,
		sib, canonical)
}

// canonicalSessionSQL keeps one listing row per native conversation: the
// earliest (started_at, id) row represents the group, and synthetic or
// native-less rows always represent themselves.
func canonicalSessionSQL(alias string) string {
	return fmt.Sprintf(`(
	%s.session_id_source = 'synthetic'
	OR COALESCE(%s.native_session_id, '') = ''
	OR NOT EXISTS (
		SELECT 1 FROM agent_sessions cnd
		WHERE cnd.organization_id = %s.organization_id
		  AND cnd.endpoint_id = %s.endpoint_id
		  AND cnd.agent_product = %s.agent_product
		  AND cnd.native_session_id = %s.native_session_id
		  AND cnd.session_id_source <> 'synthetic'
		  AND (cnd.started_at, cnd.id) < (%s.started_at, %s.id)
	)
)`, alias, alias, alias, alias, alias, alias, alias, alias)
}

// sessionPageColumns lists the Session contract fields plus the endpoint
// hostname and registered owner joined for the listing row.
const sessionPageColumns = `s.id, s.endpoint_id, s.os_user_id, s.agent_instance_id, s.agent_product,
       s.native_session_id, s.session_id_source, s.status, s.cwd, s.transcript_path,
       s.parent_session_id, s.started_at, s.ended_at, s.last_event_at,
       COALESCE(e.hostname, ''), COALESCE(e.owner_name, ''), COALESCE(e.owner_account, '')`

// sessionPageScope builds the organization-scoped, non-time filter clause used
// by the page, summary and new-count queries. The caller must add its own
// activity/started_at bounds.
func sessionPageScope(orgID, endpointID, osUserID, agentProduct, agentInstanceID string,
	status runtime.SessionStatus, risk string, allowPromptSearch bool, search string,
	asOf time.Time) (string, []any) {
	args := []any{orgID}
	clause := "s.organization_id = $1"
	// One native session is one listing row even when Hook/Mods reported it
	// under different identities.
	clause += " AND " + canonicalSessionSQL("s")
	addEq := func(column, value string) {
		if value == "" {
			return
		}
		args = append(args, value)
		clause += fmt.Sprintf(" AND %s = $%d", column, len(args))
	}
	addEq("s.endpoint_id", endpointID)
	addEq("s.os_user_id", osUserID)
	addEq("s.agent_product", agentProduct)
	addEq("s.agent_instance_id", agentInstanceID)
	if status != "" {
		args = append(args, string(status))
		if status == runtime.SessionActive {
			// resumed means the session is still being used; the "active"
			// filter must include it, matching the cursor listing.
			clause += fmt.Sprintf(" AND s.status IN ($%d, 'resumed')", len(args))
		} else {
			clause += fmt.Sprintf(" AND s.status = $%d", len(args))
		}
	}
	switch risk {
	case "risk":
		args = append(args, asOf)
		// 风险判定按整个原生会话聚合：事件可能落在同会话的任一内部行上。
		// EXISTS 命中即短路。
		clause += fmt.Sprintf(` AND EXISTS (
			SELECT 1 FROM agent_sessions rsib
			JOIN runtime_events re
			  ON re.organization_id = rsib.organization_id AND re.session_id = rsib.id
			JOIN policy_decisions d
			  ON d.organization_id = re.organization_id AND d.event_id = re.event_id
			WHERE %s
			  AND d.observed_at <= $%d
			  AND d.action IN ('denied','would_block','redacted','would_redact')
		)`, sessionSiblingScopeSQL("rsib", "s"), len(args))
	case "gap":
		args = append(args, asOf)
		clause += fmt.Sprintf(` AND EXISTS (
			SELECT 1 FROM agent_sessions gsib
			JOIN runtime_events ge
			  ON ge.organization_id = gsib.organization_id AND ge.session_id = gsib.id
			WHERE %s
			  AND ge.observed_at <= $%d
			  AND ge.native_event_name = 'AxivowCoverageGap'
		)`, sessionSiblingScopeSQL("gsib", "s"), len(args))
	}
	if search = strings.TrimSpace(search); search != "" {
		args = append(args, search)
		n := len(args)
		// Search is literal (strpos), not LIKE, so caller input cannot become a
		// wildcard. Prompt text and stored AI titles are only searched when the
		// caller holds runtime:read_sensitive; otherwise they would leak
		// through q hits. Identity columns, prompts and titles are matched
		// across the whole native conversation, not just the representative
		// row.
		clause += fmt.Sprintf(` AND (
			strpos(lower(s.id::text), lower($%d)) > 0
			OR strpos(lower(COALESCE(e.hostname, '')), lower($%d)) > 0
			OR strpos(lower(s.agent_product), lower($%d)) > 0
			OR EXISTS (
				SELECT 1 FROM agent_sessions usib
				WHERE %s
				  AND strpos(lower(usib.os_user_id), lower($%d)) > 0
			)`, n, n, n, sessionSiblingScopeSQL("usib", "s"), n)
		if allowPromptSearch {
			// AI titles are model paraphrases of the prompt, so searching only
			// runtime_events would miss the text the console actually shows.
			clause += fmt.Sprintf(`
			OR strpos(lower(COALESCE(s.title, '')), lower($%d)) > 0
			OR EXISTS (
				SELECT 1 FROM agent_sessions tsib
				WHERE %s
				  AND strpos(lower(tsib.title), lower($%d)) > 0
			)
			OR EXISTS (
				SELECT 1 FROM agent_sessions qsib
				JOIN runtime_events qe
				  ON qe.organization_id = qsib.organization_id AND qe.session_id = qsib.id
				WHERE %s
				  AND strpos(lower(COALESCE(qe.normalized_fields->>'prompt', '')), lower($%d)) > 0
			)`, n, sessionSiblingScopeSQL("tsib", "s"), n, sessionSiblingScopeSQL("qsib", "s"), n)
		}
		clause += "\n\t\t)"
	}
	return clause, args
}

// appendSessionActivityBound adds an inclusive/exclusive bound on the session
// activity key. Zero times are left out so callers can omit a bound.
func appendSessionActivityBound(clause string, args []any, op string, at time.Time) (string, []any) {
	if at.IsZero() {
		return clause, args
	}
	args = append(args, at)
	return fmt.Sprintf("%s AND %s %s $%d", clause, sessionActivitySQL, op, len(args)), args
}

// ListSessionPage returns one page of an as_of snapshot. Ordering and the
// activity bounds are applied in SQL so a later session cannot move an
// existing page.
func (s *Store) ListSessionPage(ctx context.Context, orgID string, query runtime.SessionPageQuery) (runtime.SessionPageResult, error) {
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = runtime.DefaultSessionPageSize
	}
	page := query.Page
	if page < 1 {
		page = 1
	}

	clause, args := sessionPageScope(orgID, query.EndpointID, query.OSUserID,
		query.AgentProduct, query.AgentInstanceID, query.Status, query.Risk,
		query.AllowPromptSearch, query.Q, query.AsOf)
	// Append as_of once and reuse its placeholder in the lateral snapshot
	// aggregate. Bounds are evaluated against the snapshot activity, not the
	// mutable last_event_at.
	args = append(args, query.AsOf)
	snapshot := fmt.Sprintf(sessionActivitySnapshotSQL, len(args))
	clause, args = appendSessionActivityBound(clause, args, ">=", query.From)
	clause, args = appendSessionActivityBound(clause, args, "<=", query.To)
	clause, args = appendSessionActivityBound(clause, args, "<=", query.AsOf)

	baseFrom := `FROM agent_sessions s
LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
` + snapshot + `
WHERE ` + clause

	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) `+baseFrom, args...).Scan(&total); err != nil {
		return runtime.SessionPageResult{}, fmt.Errorf("统计会话页: %w", err)
	}

	// Clamp the requested page to the actual page count. The handler already
	// rejected page > max_page; a page beyond the current data returns the last
	// page instead of a misleading empty page.
	actualPages := 1
	if total > 0 {
		actualPages = (total + pageSize - 1) / pageSize
	}
	if page > actualPages {
		page = actualPages
	}

	direction := "DESC"
	if query.OrderOldest {
		direction = "ASC"
	}
	rowArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	pageSQL := fmt.Sprintf(`SELECT %s
%s
ORDER BY %s %s, s.id %s
LIMIT $%d OFFSET $%d`,
		sessionPageColumns, baseFrom, sessionActivitySQL, direction, direction, len(rowArgs)-1, len(rowArgs))

	rows, err := s.pool.Query(ctx, pageSQL, rowArgs...)
	if err != nil {
		return runtime.SessionPageResult{}, fmt.Errorf("查询会话页: %w", err)
	}
	defer rows.Close()

	items := make([]runtime.SessionPageItem, 0, pageSize)
	ids := make([]string, 0, pageSize)
	for rows.Next() {
		var item runtime.SessionPageItem
		var ownerName, ownerAccount string
		if err := rows.Scan(&item.ID, &item.EndpointID, &item.OSUserID, &item.AgentInstanceID,
			&item.AgentProduct, &item.NativeSessionID, &item.SessionIDSource, &item.Status,
			&item.Cwd, &item.TranscriptPath, &item.ParentSessionID, &item.StartedAt,
			&item.EndedAt, &item.LastEventAt, &item.Hostname, &ownerName, &ownerAccount); err != nil {
			return runtime.SessionPageResult{}, fmt.Errorf("读取会话页行: %w", err)
		}
		item.EndpointOwner = runtime.NewEndpointOwner(ownerName, ownerAccount)
		items = append(items, item)
		ids = append(ids, item.ID)
	}
	if err := rows.Err(); err != nil {
		return runtime.SessionPageResult{}, fmt.Errorf("遍历会话页: %w", err)
	}

	if len(ids) > 0 {
		risks, err := s.sessionPolicyCounts(ctx, orgID, ids, query.AsOf)
		if err != nil {
			return runtime.SessionPageResult{}, err
		}
		gaps, err := s.sessionCoverageGapCounts(ctx, orgID, ids, query.AsOf)
		if err != nil {
			return runtime.SessionPageResult{}, err
		}
		for i := range items {
			counts := risks[items[i].ID]
			items[i].RiskCount = counts.Risk
			items[i].BlockedCount = counts.Blocked
			items[i].CoverageGapCount = gaps[items[i].ID]
		}
	}

	hasNewer, err := s.sessionHasNewer(ctx, orgID, query, time.Now().UTC())
	if err != nil {
		return runtime.SessionPageResult{}, err
	}
	return runtime.SessionPageResult{Items: items, Total: total, Page: page, HasNewer: hasNewer}, nil
}

// sessionHasNewer reports whether sessions matching the same non-time filters
// became active after the snapshot. It is a banner signal only.
func (s *Store) sessionHasNewer(ctx context.Context, orgID string, query runtime.SessionPageQuery, now time.Time) (bool, error) {
	clause, args := sessionPageScope(orgID, query.EndpointID, query.OSUserID,
		query.AgentProduct, query.AgentInstanceID, query.Status, query.Risk,
		query.AllowPromptSearch, query.Q, query.AsOf)
	clause, args = appendSessionActivityBound(clause, args, ">", query.AsOf)
	clause, args = appendSessionActivityBound(clause, args, "<=", now)

	baseFrom := `FROM agent_sessions s
LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
` + sessionActivityLatestSQL + `
WHERE ` + clause
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 `+baseFrom+` LIMIT 1)`, args...).Scan(&exists); err != nil {
		return false, fmt.Errorf("检查新会话: %w", err)
	}
	return exists, nil
}

// sessionPolicyCounts aggregates policy decisions per session. Decisions carry
// no session id; they are joined through the triggering event, using the same
// action buckets as the terminal risk view.
//
// The page ids are canonical UUIDs, so they bind as uuid[] and use the
// (organization_id, session_id, observed_at) event index; `session_id::text`
// would force a per-row cast and defeat it. The decision lookup rides the
// (organization_id, event_id) index added for this join.
func (s *Store) sessionPolicyCounts(ctx context.Context, orgID string, sessionIDs []string, asOf time.Time) (map[string]agentRisk, error) {
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT canon.id::text,
       COUNT(*) FILTER (WHERE d.action IN ('denied','would_block','redacted','would_redact')),
       COUNT(*) FILTER (WHERE d.action = 'denied')
FROM agent_sessions canon
JOIN agent_sessions sib ON %s
JOIN runtime_events e
  ON e.organization_id = sib.organization_id AND e.session_id = sib.id
JOIN policy_decisions d
  ON d.organization_id = e.organization_id AND d.event_id = e.event_id
WHERE canon.organization_id = $1
  AND canon.id = ANY($2::uuid[])
  AND d.observed_at <= $3
  AND d.action IN ('denied','would_block','redacted','would_redact')
GROUP BY canon.id`, sessionSiblingScopeSQL("sib", "canon")), orgID, sessionIDs, asOf)
	if err != nil {
		return nil, fmt.Errorf("统计会话策略决定: %w", err)
	}
	defer rows.Close()
	out := make(map[string]agentRisk, len(sessionIDs))
	for rows.Next() {
		var sessionID string
		var risk, blocked int
		if err := rows.Scan(&sessionID, &risk, &blocked); err != nil {
			return nil, fmt.Errorf("读取会话策略决定: %w", err)
		}
		out[sessionID] = agentRisk{Risk: risk, Blocked: blocked}
	}
	return out, rows.Err()
}

// sessionCoverageGapCounts counts AxivowCoverageGap events per session. The
// partial index on (organization_id, session_id, observed_at) covers exactly
// this predicate; binding the page ids as uuid[] keeps it usable.
func (s *Store) sessionCoverageGapCounts(ctx context.Context, orgID string, sessionIDs []string, asOf time.Time) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT canon.id::text, COUNT(*)
FROM agent_sessions canon
JOIN agent_sessions sib ON %s
JOIN runtime_events e
  ON e.organization_id = sib.organization_id AND e.session_id = sib.id
WHERE canon.organization_id = $1
  AND canon.id = ANY($2::uuid[])
  AND e.native_event_name = 'AxivowCoverageGap'
  AND e.observed_at <= $3
GROUP BY canon.id`, sessionSiblingScopeSQL("sib", "canon")), orgID, sessionIDs, asOf)
	if err != nil {
		return nil, fmt.Errorf("统计会话覆盖缺口: %w", err)
	}
	defer rows.Close()
	out := make(map[string]int, len(sessionIDs))
	for rows.Next() {
		var sessionID string
		var count int
		if err := rows.Scan(&sessionID, &count); err != nil {
			return nil, fmt.Errorf("读取会话覆盖缺口: %w", err)
		}
		out[sessionID] = count
	}
	return out, rows.Err()
}

// SummarizeSessions returns exact counts for the filtered snapshot. The
// response labels them exact rather than presenting approximate values.
func (s *Store) SummarizeSessions(ctx context.Context, orgID string, query runtime.SessionSummaryQuery) (runtime.SessionSummary, error) {
	clause, args := sessionPageScope(orgID, query.EndpointID, query.OSUserID,
		query.AgentProduct, "", query.Status, query.Risk, query.AllowPromptSearch, query.Q, query.AsOf)
	args = append(args, query.AsOf)
	asOfArg := len(args)
	snapshot := fmt.Sprintf(sessionActivitySnapshotSQL, asOfArg)
	clause, args = appendSessionActivityBound(clause, args, ">=", query.From)
	clause, args = appendSessionActivityBound(clause, args, "<=", query.To)
	clause, args = appendSessionActivityBound(clause, args, "<=", query.AsOf)

	summary := runtime.SessionSummary{
		AsOf:           query.AsOf,
		CountPrecision: runtime.SessionCountPrecisionExact,
	}
	// Risk and coverage-gap evidence is aggregated over the whole native
	// conversation, matching the page filters and per-row counts.
	summarySQL := fmt.Sprintf(`
SELECT COUNT(*),
       COUNT(*) FILTER (WHERE s.status IN ('active','resumed')),
       COUNT(*) FILTER (WHERE s.status = 'ended'),
       COUNT(*) FILTER (WHERE EXISTS (
           SELECT 1 FROM agent_sessions rsib
           JOIN runtime_events re
             ON re.organization_id = rsib.organization_id AND re.session_id = rsib.id
           JOIN policy_decisions d
             ON d.organization_id = re.organization_id AND d.event_id = re.event_id
           WHERE %s
             AND d.observed_at <= $%d
             AND d.action IN ('denied','would_block','redacted','would_redact')
       )),
       COUNT(*) FILTER (WHERE EXISTS (
           SELECT 1 FROM agent_sessions gsib
           JOIN runtime_events ge
             ON ge.organization_id = gsib.organization_id AND ge.session_id = gsib.id
           WHERE %s
             AND ge.native_event_name = 'AxivowCoverageGap'
             AND ge.observed_at <= $%d
       ))
FROM agent_sessions s
LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
%s
WHERE %s`,
		sessionSiblingScopeSQL("rsib", "s"), asOfArg,
		sessionSiblingScopeSQL("gsib", "s"), asOfArg,
		snapshot, clause)
	err := s.pool.QueryRow(ctx, summarySQL, args...).Scan(
		&summary.ApproxTotal, &summary.ApproxActive, &summary.ApproxEnded,
		&summary.ApproxRisky, &summary.ApproxCoverageGaps)
	if err != nil {
		return runtime.SessionSummary{}, fmt.Errorf("统计会话摘要: %w", err)
	}

	// The terminal view needs per-endpoint totals under the same filters;
	// sharing the WHERE clause keeps the groups consistent with the totals.
	endpointCounts, err := s.summarizeEndpointCounts(ctx, clause, args, snapshot, asOfArg)
	if err != nil {
		return runtime.SessionSummary{}, err
	}
	summary.EndpointCounts = endpointCounts

	endpointSQL := `SELECT COUNT(*), COUNT(*) FILTER (WHERE status = 'online')
FROM endpoints WHERE organization_id = $1`
	endpointArgs := []any{orgID}
	if query.EndpointID != "" {
		endpointSQL += ` AND id = $2`
		endpointArgs = append(endpointArgs, query.EndpointID)
	}
	if err := s.pool.QueryRow(ctx, endpointSQL, endpointArgs...).Scan(
		&summary.TotalEndpoints, &summary.OnlineEndpoints); err != nil {
		return runtime.SessionSummary{}, fmt.Errorf("统计在线端点: %w", err)
	}
	return summary, nil
}

// CountNewSessions counts sessions created (started_at) in (Since, Until].
func (s *Store) CountNewSessions(ctx context.Context, orgID string, query runtime.NewSessionQuery) (int, error) {
	args := []any{orgID, query.Since, query.Until}
	// New sessions are counted per native conversation, not per internal row.
	clause := "organization_id = $1 AND started_at > $2 AND started_at <= $3 AND " +
		canonicalSessionSQL("agent_sessions")
	if query.EndpointID != "" {
		args = append(args, query.EndpointID)
		clause += fmt.Sprintf(" AND endpoint_id = $%d", len(args))
	}
	if query.OSUserID != "" {
		args = append(args, query.OSUserID)
		clause += fmt.Sprintf(" AND os_user_id = $%d", len(args))
	}
	if query.AgentProduct != "" {
		args = append(args, query.AgentProduct)
		clause += fmt.Sprintf(" AND agent_product = $%d", len(args))
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_sessions WHERE `+clause, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("统计新会话: %w", err)
	}
	return count, nil
}
