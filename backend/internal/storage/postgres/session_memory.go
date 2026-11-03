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
		slog.Warn("会话记忆提取失败，已跳过且未阻断事件摄入",
			"event_id", e.EventID, "session_id", sessionID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT session_memory"); err != nil {
		slog.Warn("释放会话记忆保存点失败",
			"event_id", e.EventID, "session_id", sessionID, "error", err)
	}
}

func (s *Store) writeSessionMemory(ctx context.Context, tx pgx.Tx, orgID, sessionID string, e runtime.Event) error {
	source := memory.SourceEvent{
		EventID:         e.EventID,
		NativeEventName: e.NativeEventName,
		Normalized:      e.NormalizedJSON,
		ObservedAt:      e.ObservedAt,
		Sequence:        e.Sequence,
		FieldCoverage:   e.FieldCoverage,
	}
	classification := memory.Classify(source)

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
	}

	degraded := []string{}
	status := memory.StatusReady
	errorCode := ""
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
   summary_source, degraded_reasons, last_error_code, updated_at)
VALUES ($1, $2, $3, 1, $4, 'none', $5::jsonb, $6, now())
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
  retention_until = GREATEST(runtime_session_memory.retention_until, now() + interval '90 days')`,
		orgID, sessionID, string(status), covered, string(reasons), errorCode)
	return err
}

// SessionMemorySnapshot 返回有界的会话记忆快照。会话不存在或跨组织时返回
// runtime.ErrNotFound；没有记忆行时返回 pending 空快照。
func (s *Store) SessionMemorySnapshot(ctx context.Context, orgID, sessionID string) (memory.Snapshot, error) {
	var exists int
	err := s.pool.QueryRow(ctx, `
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
	recent, recentTruncated, err := s.sessionMemoryRecent(ctx, orgID, sessionID, memory.MaxRecentProjections)
	if err != nil {
		return memory.Snapshot{}, err
	}
	digest, err := s.sessionMemoryDigest(ctx, orgID, sessionID, state)
	if err != nil {
		return memory.Snapshot{}, err
	}
	return memory.BuildSnapshot(memory.SnapshotInput{
		SessionID:       sessionID,
		HasState:        hasState,
		State:           state,
		Keys:            keys,
		Recent:          recent,
		Digest:          digest,
		KeysTruncated:   keysTruncated,
		RecentTruncated: recentTruncated,
		Now:             time.Now().UTC(),
	}), nil
}

func (s *Store) sessionMemoryState(ctx context.Context, orgID, sessionID string) (memory.State, bool, error) {
	var (
		state   memory.State
		status  string
		reasons []byte
	)
	err := s.pool.QueryRow(ctx, `
SELECT status, total_event_count, covered_event_count, summary_source,
       degraded_reasons, last_error_code, updated_at, retention_until
FROM runtime_session_memory
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(
		&status, &state.TotalEventCount, &state.CoveredEventCount, &state.SummarySource,
		&reasons, &state.LastErrorCode, &state.UpdatedAt, &state.RetentionUntil)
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
ORDER BY observed_at DESC, sequence DESC, event_id DESC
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

func (s *Store) sessionMemoryDigest(ctx context.Context, orgID, sessionID string, state memory.State) (memory.Digest, error) {
	byEventKind, err := s.memoryFacets(ctx, `
SELECT event_kind, count(*) FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2 AND event_kind <> ''
GROUP BY event_kind`, orgID, sessionID)
	if err != nil {
		return memory.Digest{}, err
	}
	byTool, err := s.memoryFacets(ctx, `
SELECT tool_name, count(*) FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2 AND tool_name <> ''
GROUP BY tool_name`, orgID, sessionID)
	if err != nil {
		return memory.Digest{}, err
	}
	paths, err := s.memoryFacets(ctx, `
SELECT path_dir, count(*) FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2 AND path_dir <> ''
GROUP BY path_dir`, orgID, sessionID)
	if err != nil {
		return memory.Digest{}, err
	}
	hosts, err := s.memoryFacets(ctx, `
SELECT url_host, count(*) FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2 AND url_host <> ''
GROUP BY url_host`, orgID, sessionID)
	if err != nil {
		return memory.Digest{}, err
	}
	keyCounts, err := s.memoryKeyCounts(ctx, orgID, sessionID)
	if err != nil {
		return memory.Digest{}, err
	}
	var first, last *time.Time
	if err := s.pool.QueryRow(ctx, `
SELECT MIN(observed_at), MAX(observed_at) FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(&first, &last); err != nil {
		return memory.Digest{}, err
	}
	return memory.BuildDigest(memory.DigestInput{
		EventCount:      state.TotalEventCount,
		ByEventKind:     byEventKind,
		ByTool:          byTool,
		Paths:           paths,
		URLHosts:        hosts,
		KeyCounts:       keyCounts,
		FirstObservedAt: first,
		LastObservedAt:  last,
	}), nil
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
