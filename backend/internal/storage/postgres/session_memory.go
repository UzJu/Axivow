package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// recordSessionMemory 在事件摄入事务内写入确定性会话记忆。任何提取或写入
// 失败都回滚到保存点并记录日志，不影响同一批事件摄入与 ACK。
func (s *Store) recordSessionMemory(ctx context.Context, tx pgx.Tx, orgID, sessionID string, e runtime.Event) {
	if !s.sessionMemoryEnabled {
		return
	}
	if strings.TrimSpace(sessionID) == "" {
		// Unlinked events cannot own a session-scoped memory row. They still
		// remain in runtime_events; skipping here avoids a savepoint error per
		// event and keeps the gap visible through the absent session memory.
		return
	}
	if _, err := tx.Exec(ctx, "SAVEPOINT session_memory"); err != nil {
		slog.Warn("创建会话记忆保存点失败",
			"event_id", e.EventID, "session_id", sessionID, "error", err)
		return
	}
	if err := s.writeSessionMemory(ctx, tx, orgID, sessionID, e); err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT session_memory"); rbErr != nil {
			slog.Warn("回滚会话记忆保存点失败",
				"event_id", e.EventID, "session_id", sessionID, "error", rbErr)
		}
		s.markSessionMemoryFailure(ctx, tx, orgID, sessionID)
		slog.Warn("会话记忆提取失败，已跳过且未阻断事件摄入",
			"event_id", e.EventID, "session_id", sessionID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT session_memory"); err != nil {
		slog.Warn("释放会话记忆保存点失败",
			"event_id", e.EventID, "session_id", sessionID, "error", err)
	}
}

// markSessionMemoryFailure records a degraded state after an extraction error.
// It runs in a nested savepoint so a secondary failure cannot abort the event
// ingestion transaction.
func (s *Store) markSessionMemoryFailure(ctx context.Context, tx pgx.Tx, orgID, sessionID string) {
	if _, err := tx.Exec(ctx, "SAVEPOINT session_memory_failure"); err != nil {
		slog.Warn("创建会话记忆失败标记保存点失败", "session_id", sessionID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory
  (organization_id, session_id, status, total_event_count, covered_event_count,
   summary_source, degraded_reasons, last_error_code, updated_at)
VALUES ($1, $2, 'degraded', 0, 0, 'none', '["memory_write_failed"]'::jsonb, 'memory_write_failed', now())
ON CONFLICT (organization_id, session_id) DO UPDATE SET
  status = 'degraded',
  degraded_reasons = CASE
    WHEN runtime_session_memory.degraded_reasons @> '["memory_write_failed"]'::jsonb
      THEN runtime_session_memory.degraded_reasons
    ELSE runtime_session_memory.degraded_reasons || '["memory_write_failed"]'::jsonb
  END,
  last_error_code = 'memory_write_failed',
  updated_at = now()`, orgID, sessionID); err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT session_memory_failure"); rbErr != nil {
			slog.Warn("回滚会话记忆失败标记保存点失败", "session_id", sessionID, "error", rbErr)
		}
		slog.Warn("记录会话记忆失败状态失败", "session_id", sessionID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT session_memory_failure"); err != nil {
		slog.Warn("释放会话记忆失败标记保存点失败", "session_id", sessionID, "error", err)
	}
}

func (s *Store) writeSessionMemory(ctx context.Context, tx pgx.Tx, orgID, sessionID string, e runtime.Event) error {
	source := memory.SourceEvent{
		EventID:         e.EventID,
		AgentProduct:    e.AgentProduct,
		NativeEventName: e.NativeEventName,
		Normalized:      e.NormalizedJSON,
		ObservedAt:      e.ObservedAt,
		Sequence:        e.Sequence,
		FieldCoverage:   e.FieldCoverage,
	}
	classification := memory.Classify(source)
	contentAllowed := strings.EqualFold(s.sessionMemoryDataPolicy, "redacted_excerpt")

	// If this is the first memory row for a session that already has events
	// (feature enabled mid-session or migration upgrade), start the counter at
	// the real event count and declare the missing historical extraction.
	initialTotal := int64(1)
	initialFirst := e.ObservedAt
	initialLast := e.ObservedAt
	startedMidSession := false
	var stateExists bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS(
  SELECT 1 FROM runtime_session_memory
  WHERE organization_id = $1 AND session_id = $2
)`, orgID, sessionID).Scan(&stateExists); err != nil {
		return err
	}
	if !stateExists {
		var eventTotal int64
		if err := tx.QueryRow(ctx, `
SELECT count(*), COALESCE(MIN(observed_at), $3), COALESCE(MAX(observed_at), $3)
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID, e.ObservedAt).Scan(
			&eventTotal, &initialFirst, &initialLast); err != nil {
			return err
		}
		if eventTotal > 1 {
			initialTotal = eventTotal
			startedMidSession = true
		}
	}

	var state memory.ExtractionState
	if classification.IsPrompt {
		// 当前事件尚未写入投影，因此计数就是“之前已提取”的数量。
		if err := tx.QueryRow(ctx, `
SELECT
  (SELECT count(*) FROM runtime_session_memory_events
   WHERE organization_id = $1 AND session_id = $2 AND event_kind = 'prompt'),
  (SELECT count(*) FROM runtime_session_memory_keys
   WHERE organization_id = $1 AND session_id = $2 AND kind = 'user_goal'),
  (SELECT count(*) FROM runtime_session_memory_keys
   WHERE organization_id = $1 AND session_id = $2 AND kind = 'constraint')`,
			orgID, sessionID).Scan(&state.PromptEvents, &state.UserGoals, &state.Constraints); err != nil {
			return err
		}
	}

	for _, key := range memory.ExtractKeys(source, classification, state) {
		if !contentAllowed {
			// metadata_only (or an unset policy) keeps the structural marker but
			// never persists prompt/tool text.
			key.Excerpt = ""
		}
		evidence, err := json.Marshal(key.EvidenceEventIDs)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory_keys
  (organization_id, session_id, event_id, kind, severity, source, excerpt, evidence_event_ids, observed_at, sequence)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10)
ON CONFLICT (organization_id, session_id, event_id, kind) DO NOTHING`,
			orgID, sessionID, key.EventID, string(key.Kind), key.Severity, key.Source,
			key.Excerpt, string(evidence), key.ObservedAt, key.Sequence); err != nil {
			return err
		}
	}

	projection, projected := memory.ProjectEvent(source, classification)
	if !contentAllowed {
		projection.Excerpt = ""
		projection.PathDir = ""
		projection.URLHost = ""
		projection.CommandDigest = ""
	}
	if projected {
		var coverage any
		if len(projection.Coverage) > 0 {
			coverage = string(projection.Coverage)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory_events
  (organization_id, session_id, event_id, observed_at, sequence, event_kind,
   tool_name, path_dir, url_host, command_digest, excerpt, coverage)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, COALESCE($12::jsonb, '[]'::jsonb))
ON CONFLICT (organization_id, session_id, event_id) DO NOTHING`,
			orgID, sessionID, projection.EventID, projection.ObservedAt, projection.Sequence,
			projection.EventKind, projection.ToolName, projection.PathDir, projection.URLHost,
			projection.CommandDigest, projection.Excerpt, coverage); err != nil {
			return err
		}
		if err := s.recordMemoryFacets(ctx, tx, orgID, sessionID, projection); err != nil {
			return err
		}
	}

	degraded := []string{}
	status := memory.StatusReady
	errorCode := ""
	if !contentAllowed {
		degraded = append(degraded, "content_redacted_by_policy")
	}
	if startedMidSession {
		degraded = append(degraded, "memory_started_mid_session")
		status = memory.StatusDegraded
		if errorCode == "" {
			errorCode = "memory_started_mid_session"
		}
	}
	if classification.ParseError && classification.EventKind != "" {
		degraded = append(degraded, "normalized_fields_unparsable")
		status = memory.StatusDegraded
		errorCode = "normalized_fields_unparsable"
	}
	if classification.IsPrompt && strings.TrimSpace(classification.Prompt) == "" {
		// Mods and other metadata-only surfaces may report that a prompt
		// happened without exposing its text. Never pretend the goal was seen;
		// record the gap instead.
		degraded = append(degraded, "prompt_text_unavailable")
		status = memory.StatusDegraded
		if errorCode == "" {
			errorCode = "prompt_text_unavailable"
		}
	}
	reasons, err := json.Marshal(degraded)
	if err != nil {
		return err
	}
	covered := 0
	if projected {
		covered = 1
	}
	_, err = tx.Exec(ctx, `
INSERT INTO runtime_session_memory
  (organization_id, session_id, status, total_event_count, covered_event_count,
   summary_source, degraded_reasons, last_error_code, updated_at,
   first_observed_at, last_observed_at)
VALUES ($1, $2, $3, $7, $4, 'none', $5::jsonb, $6, now(), $8, $9)
ON CONFLICT (organization_id, session_id) DO UPDATE SET
  status = CASE
    WHEN runtime_session_memory.status = 'degraded' OR EXCLUDED.status = 'degraded' THEN 'degraded'
    ELSE 'ready'
  END,
  total_event_count = runtime_session_memory.total_event_count + 1,
  covered_event_count = runtime_session_memory.covered_event_count + EXCLUDED.covered_event_count,
  summary_source = 'none',
  degraded_reasons = CASE
    WHEN EXCLUDED.degraded_reasons = '[]'::jsonb THEN runtime_session_memory.degraded_reasons
    WHEN runtime_session_memory.degraded_reasons @> EXCLUDED.degraded_reasons THEN runtime_session_memory.degraded_reasons
    ELSE runtime_session_memory.degraded_reasons || EXCLUDED.degraded_reasons
  END,
  last_error_code = CASE
    WHEN EXCLUDED.last_error_code <> '' THEN EXCLUDED.last_error_code
    ELSE runtime_session_memory.last_error_code
  END,
  updated_at = now(),
  first_observed_at = LEAST(
    COALESCE(runtime_session_memory.first_observed_at, EXCLUDED.first_observed_at),
    EXCLUDED.first_observed_at),
  last_observed_at = GREATEST(
    COALESCE(runtime_session_memory.last_observed_at, EXCLUDED.last_observed_at),
    EXCLUDED.last_observed_at),
  retention_until = GREATEST(runtime_session_memory.retention_until, now() + interval '90 days')`,
		orgID, sessionID, string(status), covered, string(reasons), errorCode, initialTotal,
		initialFirst, initialLast)
	return err
}

// recordMemoryFacets maintains the bounded digest counters incrementally.
// Reads then use a handful of indexed top-N queries instead of scanning every
// projection each time a judgment runs.
func (s *Store) recordMemoryFacets(ctx context.Context, tx pgx.Tx, orgID, sessionID string, p memory.Projection) error {
	facets := []struct {
		kind  string
		value string
	}{
		{"event_kind", p.EventKind},
		{"tool", p.ToolName},
		{"path", p.PathDir},
		{"host", p.URLHost},
	}
	for _, facet := range facets {
		if facet.value == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory_facets
  (organization_id, session_id, facet_kind, facet_value, count)
VALUES ($1, $2, $3, $4, 1)
ON CONFLICT (organization_id, session_id, facet_kind, facet_value) DO UPDATE SET
  count = runtime_session_memory_facets.count + 1`,
			orgID, sessionID, facet.kind, facet.value); err != nil {
			return err
		}
	}
	return nil
}

// SessionMemorySnapshotByNative resolves a product-native session and returns
// its bounded snapshot. The synchronous judge uses this because its current
// event may not have been ingested yet; no synthetic event is fabricated.
func (s *Store) SessionMemorySnapshotByNative(ctx context.Context, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID string, limit int) (memory.Snapshot, string, error) {
	if strings.TrimSpace(nativeSessionID) == "" {
		return memory.Snapshot{}, "", runtime.ErrNotFound
	}
	var sessionID string
	err := s.pool.QueryRow(ctx, `
SELECT id FROM agent_sessions
WHERE organization_id = $1 AND endpoint_id = $2 AND os_user_id = $3
  AND agent_instance_id = $4 AND agent_product = $5 AND native_session_id = $6
ORDER BY last_event_at DESC
LIMIT 1`, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.Snapshot{}, "", runtime.ErrNotFound
	}
	if err != nil {
		return memory.Snapshot{}, "", err
	}
	snapshot, err := s.SessionMemorySnapshotLimit(ctx, orgID, sessionID, limit)
	return snapshot, sessionID, err
}

// SessionMemorySnapshot returns the bounded memory snapshot. A missing session
// or cross-organization access returns runtime.ErrNotFound; no memory row
// returns a pending empty snapshot.
func (s *Store) SessionMemorySnapshot(ctx context.Context, orgID, sessionID string) (memory.Snapshot, error) {
	return s.sessionMemorySnapshot(ctx, orgID, sessionID, memory.MaxRecentProjections)
}

// SessionMemorySnapshotLimit returns the same snapshot with a caller-selected
// recent window. It is used by continuous judgment so recent_window_events can
// exceed the API's default without changing the public endpoint.
func (s *Store) SessionMemorySnapshotLimit(ctx context.Context, orgID, sessionID string, limit int) (memory.Snapshot, error) {
	if limit <= 0 {
		limit = memory.MaxRecentProjections
	}
	if limit > 200 {
		limit = 200
	}
	return s.sessionMemorySnapshot(ctx, orgID, sessionID, limit)
}

func (s *Store) sessionMemorySnapshot(ctx context.Context, orgID, sessionID string, recentLimit int) (memory.Snapshot, error) {
	settings, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return memory.Snapshot{}, err
	}
	if !settings.SessionMemory.Enabled {
		return memory.Snapshot{}, memory.ErrDisabled
	}
	var exists int
	err = s.pool.QueryRow(ctx, `
SELECT 1 FROM agent_sessions WHERE organization_id = $1 AND id = $2`, orgID, sessionID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.Snapshot{}, runtime.ErrNotFound
	}
	if err != nil {
		return memory.Snapshot{}, err
	}

	state, hasState, err := s.sessionMemoryState(ctx, orgID, sessionID)
	if err != nil {
		return memory.Snapshot{}, err
	}
	keys, keysTruncated, err := s.sessionMemoryKeys(ctx, orgID, sessionID, memory.MaxSnapshotKeys)
	if err != nil {
		return memory.Snapshot{}, err
	}
	// 读端先核对目标/约束键的源事件来源；不可靠的键不进入 intent。
	now := time.Now().UTC()
	keys, originReasons, err := s.verifyKeyOrigins(ctx, orgID, sessionID, keys, now)
	if err != nil {
		return memory.Snapshot{}, err
	}
	if len(originReasons) > 0 {
		state.DegradedReasons = append(state.DegradedReasons, originReasons...)
		if state.Status == memory.StatusReady {
			state.Status = memory.StatusDegraded
		}
	}
	recent, recentTruncated, err := s.sessionMemoryRecent(ctx, orgID, sessionID, recentLimit)
	if err != nil {
		return memory.Snapshot{}, err
	}
	digest, err := s.sessionMemoryDigest(ctx, orgID, sessionID, state)
	if err != nil {
		return memory.Snapshot{}, err
	}
	snapshot := memory.BuildSnapshot(memory.SnapshotInput{
		SessionID:       sessionID,
		HasState:        hasState,
		State:           state,
		Keys:            keys,
		Recent:          recent,
		Digest:          digest,
		KeysTruncated:   keysTruncated,
		RecentTruncated: recentTruncated,
		Now:             now,
	})
	if hasState {
		if purged, err := s.sessionMemorySourcePurged(ctx, orgID, sessionID); err == nil && purged {
			snapshot.Coverage.EventsPurged = true
		}
	}
	if settings.SessionMemory.Summary.Enabled && strings.EqualFold(settings.DataPolicy, "redacted_excerpt") {
		if summary, err := s.SessionMemorySummary(ctx, orgID, sessionID); err == nil && summary.Available {
			snapshot.Summary = &summary
			snapshot.Coverage.SummaryAvailable = true
			snapshot.Coverage.SummarySource = memory.SummarySourceModel
		}
	}
	return snapshot, nil
}

// sessionMemorySourcePurged reports whether any key/projection references an
// event that is no longer present in runtime_events. This is stronger than
// comparing the memory row's retention deadline: a long-running session can
// outlive individual source events.
func (s *Store) sessionMemorySourcePurged(ctx context.Context, orgID, sessionID string) (bool, error) {
	var purged bool
	err := s.pool.QueryRow(ctx, `
SELECT EXISTS(
  SELECT 1 FROM runtime_session_memory_keys k
  WHERE k.organization_id = $1 AND k.session_id = $2
    AND NOT EXISTS (
      SELECT 1 FROM runtime_events e
      WHERE e.organization_id = k.organization_id
        AND e.session_id = k.session_id
        AND e.event_id = k.event_id
    )
  UNION ALL
  SELECT 1 FROM (
    SELECT event_id FROM runtime_session_memory_events
    WHERE organization_id = $1 AND session_id = $2
    ORDER BY observed_at DESC, sequence DESC
    LIMIT 20
  ) m
  WHERE NOT EXISTS (
      SELECT 1 FROM runtime_events e
      WHERE e.organization_id = $1
        AND e.session_id = $2
        AND e.event_id = m.event_id
    )
)`, orgID, sessionID).Scan(&purged)
	return purged, err
}

func (s *Store) sessionMemoryState(ctx context.Context, orgID, sessionID string) (memory.State, bool, error) {
	var (
		state   memory.State
		status  string
		reasons []byte
	)
	err := s.pool.QueryRow(ctx, `
SELECT status, total_event_count, covered_event_count, summary_source,
       degraded_reasons, last_error_code, updated_at, retention_until,
       first_observed_at, last_observed_at
FROM runtime_session_memory
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(
		&status, &state.TotalEventCount, &state.CoveredEventCount, &state.SummarySource,
		&reasons, &state.LastErrorCode, &state.UpdatedAt, &state.RetentionUntil,
		&state.FirstObservedAt, &state.LastObservedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.State{}, false, nil
	}
	if err != nil {
		return memory.State{}, false, err
	}
	state.Status = memory.Status(status)
	if len(reasons) > 0 {
		if err := json.Unmarshal(reasons, &state.DegradedReasons); err != nil {
			state.DegradedReasons = []string{"degraded_reasons_unparsable"}
		}
	}
	return state, true, nil
}

func (s *Store) sessionMemoryKeys(ctx context.Context, orgID, sessionID string, limit int) ([]memory.Key, bool, error) {
	// user_goal / constraint 是长会话必须始终保留的固定记忆，不能被数量上限
	// 淘汰；其余标记按时间倒序填充剩余名额。取回后再按时间升序输出。
	rows, err := s.pool.Query(ctx, `
SELECT event_id, kind, severity, source, excerpt, evidence_event_ids, observed_at, sequence
FROM runtime_session_memory_keys
WHERE organization_id = $1 AND session_id = $2
ORDER BY
  CASE kind
    WHEN 'user_goal' THEN 0
    WHEN 'constraint' THEN 1
    WHEN 'high_risk' THEN 2
    WHEN 'deny' THEN 3
    WHEN 'sensitive' THEN 4
    ELSE 5
  END,
  observed_at DESC, sequence DESC, event_id DESC
LIMIT $3`, orgID, sessionID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []memory.Key
	for rows.Next() {
		var (
			key      memory.Key
			kind     string
			evidence []byte
		)
		if err := rows.Scan(&key.EventID, &kind, &key.Severity, &key.Source, &key.Excerpt,
			&evidence, &key.ObservedAt, &key.Sequence); err != nil {
			return nil, false, err
		}
		key.Kind = memory.Kind(kind)
		key.EvidenceEventIDs = []string{}
		if len(evidence) > 0 {
			if err := json.Unmarshal(evidence, &key.EvidenceEventIDs); err != nil {
				key.EvidenceEventIDs = []string{}
			}
		}
		if key.EvidenceEventIDs == nil {
			key.EvidenceEventIDs = []string{}
		}
		out = append(out, key)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	truncated := len(out) > limit
	if truncated {
		out = out[:limit]
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.Before(out[j].ObservedAt)
		}
		if out[i].Sequence != out[j].Sequence {
			return out[i].Sequence < out[j].Sequence
		}
		return out[i].EventID < out[j].EventID
	})
	return out, truncated, nil
}

func (s *Store) sessionMemoryRecent(ctx context.Context, orgID, sessionID string, limit int) ([]memory.Projection, bool, error) {
	rows, err := s.pool.Query(ctx, `
SELECT event_id, observed_at, sequence, event_kind, tool_name, path_dir, url_host,
       command_digest, excerpt, coverage
FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2
ORDER BY observed_at DESC, sequence DESC
LIMIT $3`, orgID, sessionID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []memory.Projection
	for rows.Next() {
		var (
			projection memory.Projection
			coverage   []byte
		)
		if err := rows.Scan(&projection.EventID, &projection.ObservedAt, &projection.Sequence,
			&projection.EventKind, &projection.ToolName, &projection.PathDir,
			&projection.URLHost, &projection.CommandDigest, &projection.Excerpt, &coverage); err != nil {
			return nil, false, err
		}
		if len(coverage) > 0 {
			projection.Coverage = append(json.RawMessage(nil), coverage...)
		}
		out = append(out, projection)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	truncated := len(out) > limit
	if truncated {
		out = out[:limit]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, truncated, nil
}

// SessionMemoryRelevant returns bounded mid-session projections related to the
// current action. It queries each indexed dimension separately and merges
// scores in Go, avoiding an OR scan over the full projection table.
func (s *Store) SessionMemoryRelevant(ctx context.Context, orgID, sessionID string, before time.Time, beforeSequence int64, toolName, pathDir, urlHost, commandDigest, searchText string, limit int) ([]memory.Projection, error) {
	settings, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if !settings.SessionMemory.Enabled {
		return nil, memory.ErrDisabled
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	type scored struct {
		projection memory.Projection
		score      int
	}
	byEvent := map[string]*scored{}
	addRows := func(column, value string, weight int) error {
		if value == "" {
			return nil
		}
		rows, err := s.pool.Query(ctx, `
SELECT event_id, observed_at, sequence, event_kind, tool_name, path_dir, url_host,
       command_digest, excerpt, coverage
FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2
  AND (observed_at < $3 OR (observed_at = $3 AND sequence < $4))
  AND `+column+` = $5
ORDER BY observed_at DESC, sequence DESC
LIMIT $6`, orgID, sessionID, before, beforeSequence, value, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				projection memory.Projection
				coverage   []byte
			)
			if err := rows.Scan(&projection.EventID, &projection.ObservedAt, &projection.Sequence,
				&projection.EventKind, &projection.ToolName, &projection.PathDir,
				&projection.URLHost, &projection.CommandDigest, &projection.Excerpt, &coverage); err != nil {
				return err
			}
			if len(coverage) > 0 {
				projection.Coverage = append(json.RawMessage(nil), coverage...)
			}
			item := byEvent[projection.EventID]
			if item == nil {
				item = &scored{projection: projection}
				byEvent[projection.EventID] = item
			}
			item.score += weight
		}
		return rows.Err()
	}
	if err := addRows("command_digest", commandDigest, 5); err != nil {
		return nil, err
	}
	if err := addRows("tool_name", toolName, 4); err != nil {
		return nil, err
	}
	if err := addRows("path_dir", pathDir, 4); err != nil {
		return nil, err
	}
	if err := addRows("url_host", urlHost, 3); err != nil {
		return nil, err
	}
	// FTS is an additional scoring dimension; it never replaces the exact
	// tool/path/URL/command indexes. The query is built from the current
	// action's bounded excerpt and only searches the projection table.
	if strings.TrimSpace(searchText) != "" {
		rows, err := s.pool.Query(ctx, `
SELECT event_id, observed_at, sequence, event_kind, tool_name, path_dir, url_host,
       command_digest, excerpt, coverage
FROM runtime_session_memory_events,
     websearch_to_tsquery('simple', $5) AS query
WHERE organization_id = $1 AND session_id = $2
  AND (observed_at < $3 OR (observed_at = $3 AND sequence < $4))
  AND search @@ query
ORDER BY ts_rank(search, query) DESC, observed_at DESC, sequence DESC
LIMIT $6`, orgID, sessionID, before, beforeSequence, searchText, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				projection memory.Projection
				coverage   []byte
			)
			if err := rows.Scan(&projection.EventID, &projection.ObservedAt, &projection.Sequence,
				&projection.EventKind, &projection.ToolName, &projection.PathDir,
				&projection.URLHost, &projection.CommandDigest, &projection.Excerpt, &coverage); err != nil {
				return nil, err
			}
			if len(coverage) > 0 {
				projection.Coverage = append(json.RawMessage(nil), coverage...)
			}
			item := byEvent[projection.EventID]
			if item == nil {
				item = &scored{projection: projection}
				byEvent[projection.EventID] = item
			}
			item.score += 6
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := make([]memory.Projection, 0, len(byEvent))
	for _, item := range byEvent {
		out = append(out, item.projection)
	}
	sort.SliceStable(out, func(i, j int) bool {
		left, right := byEvent[out[i].EventID].score, byEvent[out[j].EventID].score
		if left != right {
			return left > right
		}
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.After(out[j].ObservedAt)
		}
		return out[i].Sequence > out[j].Sequence
	})
	if len(out) > limit {
		out = out[:limit]
	}
	// Return ascending for context assembly, matching Recent.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (s *Store) sessionMemoryDigest(ctx context.Context, orgID, sessionID string, state memory.State) (memory.Digest, error) {
	byEventKind, err := s.memoryFacetTop(ctx, orgID, sessionID, "event_kind", 0)
	if err != nil {
		return memory.Digest{}, err
	}
	byTool, err := s.memoryFacetTop(ctx, orgID, sessionID, "tool", 50)
	if err != nil {
		return memory.Digest{}, err
	}
	paths, err := s.memoryFacetTop(ctx, orgID, sessionID, "path", 5)
	if err != nil {
		return memory.Digest{}, err
	}
	hosts, err := s.memoryFacetTop(ctx, orgID, sessionID, "host", 5)
	if err != nil {
		return memory.Digest{}, err
	}
	keyCounts, err := s.memoryKeyCounts(ctx, orgID, sessionID)
	if err != nil {
		return memory.Digest{}, err
	}
	return memory.BuildDigest(memory.DigestInput{
		EventCount:      state.TotalEventCount,
		ByEventKind:     byEventKind,
		ByTool:          byTool,
		Paths:           paths,
		URLHosts:        hosts,
		KeyCounts:       keyCounts,
		FirstObservedAt: state.FirstObservedAt,
		LastObservedAt:  state.LastObservedAt,
	}), nil
}

// memoryFacetTop reads a bounded, indexed facet slice. limit=0 returns all
// values for small dimensions such as event_kind.
func (s *Store) memoryFacetTop(ctx context.Context, orgID, sessionID, kind string, limit int) ([]memory.Facet, error) {
	query := `
SELECT facet_value, count FROM runtime_session_memory_facets
WHERE organization_id = $1 AND session_id = $2 AND facet_kind = $3
ORDER BY count DESC, facet_value ASC`
	args := []any{orgID, sessionID, kind}
	if limit > 0 {
		query += " LIMIT $4"
		args = append(args, limit)
	}
	return s.memoryFacets(ctx, query, args...)
}

func (s *Store) memoryFacets(ctx context.Context, query string, args ...any) ([]memory.Facet, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory.Facet
	for rows.Next() {
		var facet memory.Facet
		if err := rows.Scan(&facet.Value, &facet.Count); err != nil {
			return nil, err
		}
		out = append(out, facet)
	}
	return out, rows.Err()
}

func (s *Store) memoryKeyCounts(ctx context.Context, orgID, sessionID string) (map[memory.Kind]int64, error) {
	rows, err := s.pool.Query(ctx, `
SELECT kind, count(*) FROM runtime_session_memory_keys
WHERE organization_id = $1 AND session_id = $2
GROUP BY kind`, orgID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[memory.Kind]int64{}
	for rows.Next() {
		var (
			kind  string
			count int64
		)
		if err := rows.Scan(&kind, &count); err != nil {
			return nil, err
		}
		counts[memory.Kind(kind)] = count
	}
	return counts, rows.Err()
}
