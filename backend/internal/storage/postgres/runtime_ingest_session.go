package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ensureSession 只负责取得会话行并推进时间范围，不解释生命周期；生命周期
// 由 Harness 投影或旧产品规则决定。一个批次内同一 Session 只调用一次，
// startedAt/lastEventAt 取该组事件的最小/最大观察时间。cwd 只做非空补齐，
// 空值不得清掉已观测的工作目录。
func ensureSession(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, startedAt, lastEventAt time.Time, cwd string) (string, error) {
	now := time.Now()
	startedAt = clampObservedAt(startedAt, now)
	lastEventAt = clampObservedAt(lastEventAt, now)
	if lastEventAt.Before(startedAt) {
		startedAt = lastEventAt
	}
	var sessionID string
	err := tx.QueryRow(ctx, `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id, session_id_source, status, started_at, last_event_at, cwd)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'active', $8, $9, COALESCE(NULLIF($10, ''), ''))
ON CONFLICT (endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
DO UPDATE SET
  last_event_at = GREATEST(COALESCE(agent_sessions.last_event_at, EXCLUDED.last_event_at), EXCLUDED.last_event_at),
  started_at = LEAST(agent_sessions.started_at, EXCLUDED.started_at),
  cwd = COALESCE(NULLIF(agent_sessions.cwd, ''), NULLIF(EXCLUDED.cwd, ''), agent_sessions.cwd)
RETURNING id`,
		orgID, e.EndpointID, e.OSUserID, e.AgentInstanceID, e.AgentProduct,
		e.NativeSessionID, sessionSource(e.SessionIDSource), startedAt, lastEventAt, cwd).Scan(&sessionID)
	return sessionID, err
}

// sessionGroupCwd 取该批次会话事件中第一个非空 cwd。字段来自 Agent 已脱敏
// 的 normalized_fields，与事件正文同源；只用于补齐会话工作目录。
func sessionGroupCwd(events []runtime.Event) string {
	for _, e := range events {
		if cwd := normalizedCwd(e.NormalizedJSON); cwd != "" {
			return cwd
		}
	}
	return ""
}

func normalizedCwd(normalized []byte) string {
	if len(normalized) == 0 {
		return ""
	}
	var fields struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(normalized, &fields); err != nil {
		return ""
	}
	cwd := strings.TrimSpace(fields.Cwd)
	if runes := []rune(cwd); len(runes) > 512 {
		cwd = string(runes[:512])
	}
	return cwd
}

// applyLegacyLifecycle 保留非 Harness 产品的既有语义：SessionEnd 结束会话，
// 新 run 覆盖仍打开的旧 run。Harness 不使用这些规则。
func applyLegacyLifecycle(ctx context.Context, tx pgx.Tx, sessionID string, e runtime.Event) error {
	if e.NativeEventName == "SessionEnd" {
		if _, err := tx.Exec(ctx, `
UPDATE agent_sessions SET status = 'ended', ended_at = COALESCE(ended_at, now())
WHERE id = $1`, sessionID); err != nil {
			return err
		}
	}
	if e.SessionRunID == "" {
		return nil
	}
	return upsertLegacySessionRun(ctx, tx, sessionID, e)
}

// upsertLegacySessionRun records a run boundary and closes runs when the session
// ends. A new run id supersedes older still-open runs for the same session.
func upsertLegacySessionRun(ctx context.Context, tx pgx.Tx, sessionID string, e runtime.Event) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM session_runs WHERE session_id = $1 AND run_id = $2)`,
		sessionID, e.SessionRunID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, `
UPDATE session_runs SET ended_at = $2, status = 'superseded'
WHERE session_id = $1 AND ended_at IS NULL`,
			sessionID, e.ObservedAt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO session_runs (organization_id, session_id, run_id, started_at, status)
VALUES ((SELECT organization_id FROM agent_sessions WHERE id = $1), $1, $2, $3, 'active')
ON CONFLICT (session_id, run_id)
DO UPDATE SET started_at = LEAST(session_runs.started_at, EXCLUDED.started_at)`,
		sessionID, e.SessionRunID, e.ObservedAt); err != nil {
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

// applyHarnessProjection 读取该 Session 已去重的事件元数据（不读正文），
// 用纯函数重算 run 与 Session 摘要后写回。
func applyHarnessProjection(ctx context.Context, tx pgx.Tx, orgID, sessionID string) error {
	rows, err := tx.Query(ctx, `
SELECT event_id, native_event_name, COALESCE(session_run_id, ''), COALESCE(normalized_fields, '{}'::jsonb), observed_at
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2 AND agent_product = $3
ORDER BY observed_at ASC, event_id ASC`, orgID, sessionID, harnessProduct)
	if err != nil {
		return err
	}
	observations := make([]runtime.HarnessEventObservation, 0, 32)
	for rows.Next() {
		var observation runtime.HarnessEventObservation
		var normalized []byte
		if err := rows.Scan(&observation.EventID, &observation.NativeEventName, &observation.SessionRunID, &normalized, &observation.ObservedAt); err != nil {
			rows.Close()
			return err
		}
		observation.Normalized = normalized
		observation.SourceSeq = storedSourceSeq(normalized)
		observations = append(observations, observation)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	projection := runtime.ProjectHarnessLifecycle(observations)
	if _, err := tx.Exec(ctx, `
UPDATE agent_sessions SET
  status = $2,
  started_at = CASE WHEN $3::timestamptz IS NULL THEN started_at ELSE LEAST(started_at, $3) END,
  last_event_at = GREATEST(COALESCE(last_event_at, $4), $4),
  -- ended_at 只由来源事实决定：恢复产生新 run 后必须清回未知，
  -- 不能让旧结束时间继续挂在 resumed 会话上。
  ended_at = $5,
  -- cwd 只做非空补齐，空值不覆盖已有工作区。
  cwd = COALESCE(NULLIF(cwd, ''), NULLIF($6, ''), cwd)
WHERE organization_id = $1 AND id = $7`,
		orgID, string(projection.Status), nullTime(projection.StartedAt), nullTime(projection.LastEventAt), projection.EndedAt, projection.Cwd, sessionID); err != nil {
		return err
	}
	for _, run := range projection.Runs {
		if _, err := tx.Exec(ctx, `
INSERT INTO session_runs (organization_id, session_id, run_id, started_at, ended_at, status, reason)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''))
ON CONFLICT (session_id, run_id) DO UPDATE SET
  started_at = LEAST(session_runs.started_at, EXCLUDED.started_at),
  ended_at = COALESCE(session_runs.ended_at, EXCLUDED.ended_at),
  status = CASE WHEN session_runs.ended_at IS NOT NULL THEN session_runs.status ELSE EXCLUDED.status END,
  -- 投影是权威结果：开始被观察到后必须清掉先前的 partial。
  reason = EXCLUDED.reason`,
			orgID, sessionID, run.RunID, run.StartedAt, run.EndedAt, run.Status, run.Reason); err != nil {
			return err
		}
	}
	return nil
}

// storedSourceSeq 读取标准化字段里的 source_seq；缺失或非法返回 0，
// 表示来源未提供，排序退回时间。
func storedSourceSeq(normalized []byte) int64 {
	if len(normalized) == 0 {
		return 0
	}
	var fields struct {
		SourceSeq json.Number `json:"source_seq"`
	}
	if err := json.Unmarshal(normalized, &fields); err != nil || fields.SourceSeq == "" {
		return 0
	}
	value, err := fields.SourceSeq.Int64()
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

func nullTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}
