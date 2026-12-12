package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime/behavior"
)

// UpsertBehaviorBaseline 写入或更新一个作用域的 fast/slow 聚合。聚合 JSONB
// 只含计数、分位与有界标签；调用方不得把事件正文或完整路径放进来。
func (s *Store) UpsertBehaviorBaseline(ctx context.Context, baseline behavior.Baseline) error {
	fast, err := json.Marshal(baseline.Fast)
	if err != nil {
		return fmt.Errorf("编码 fast 窗口: %w", err)
	}
	slow, err := json.Marshal(baseline.Slow)
	if err != nil {
		return fmt.Errorf("编码 slow 窗口: %w", err)
	}
	latest := []byte("{}")
	if baseline.Latest != nil {
		latest, err = json.Marshal(baseline.Latest)
		if err != nil {
			return fmt.Errorf("编码最新特征: %w", err)
		}
	}
	updatedAt := baseline.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO runtime_behavior_baselines
  (organization_id, endpoint_id, agent_product, role, fast_window, slow_window,
   latest_features, sample_sessions, window_start, window_end, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (organization_id, endpoint_id, agent_product, role)
DO UPDATE SET
  fast_window = EXCLUDED.fast_window,
  slow_window = EXCLUDED.slow_window,
  latest_features = EXCLUDED.latest_features,
  sample_sessions = EXCLUDED.sample_sessions,
  window_start = EXCLUDED.window_start,
  window_end = EXCLUDED.window_end,
  updated_at = EXCLUDED.updated_at`,
		baseline.OrganizationID, baseline.EndpointID, baseline.AgentProduct, baseline.Role,
		fast, slow, latest, baseline.SampleSessions, baseline.WindowStart, baseline.WindowEnd,
		updatedAt)
	if err != nil {
		return fmt.Errorf("写入行为基线: %w", err)
	}
	return nil
}

// ApplyBehaviorBaseline 在一个事务内锁定作用域行、读取当前聚合、调用 mutate
// 并把结果与已处理会话一起写回。`INSERT ... ON CONFLICT DO UPDATE` 负责在行
// 不存在时创建占位行并取得行锁，两个 Worker 并发更新同一作用域时不会丢更新。
// 唯一键冲突（极端并发下）重试一次。
func (s *Store) ApplyBehaviorBaseline(ctx context.Context, orgID, endpointID, agentProduct, role string,
	mutate func(prior behavior.Baseline, found bool) (behavior.Baseline, error), sessionIDs []string) (behavior.Baseline, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		baseline, err := s.applyBehaviorBaselineOnce(ctx, orgID, endpointID, agentProduct, role, mutate, sessionIDs)
		if err == nil {
			return baseline, nil
		}
		lastErr = err
		if attempt == 0 && isUniqueViolation(err) {
			continue
		}
		break
	}
	return behavior.Baseline{}, lastErr
}

func (s *Store) applyBehaviorBaselineOnce(ctx context.Context, orgID, endpointID, agentProduct, role string,
	mutate func(prior behavior.Baseline, found bool) (behavior.Baseline, error), sessionIDs []string) (behavior.Baseline, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return behavior.Baseline{}, fmt.Errorf("开启行为基线事务: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var fast, slow, latest []byte
	var sampleSessions int
	var windowStart, windowEnd, updatedAt time.Time
	err = tx.QueryRow(ctx, `
INSERT INTO runtime_behavior_baselines (organization_id, endpoint_id, agent_product, role)
VALUES ($1, $2, $3, $4)
ON CONFLICT (organization_id, endpoint_id, agent_product, role)
DO UPDATE SET updated_at = runtime_behavior_baselines.updated_at
RETURNING fast_window, slow_window, latest_features, sample_sessions,
          window_start, window_end, updated_at`,
		orgID, endpointID, agentProduct, role).
		Scan(&fast, &slow, &latest, &sampleSessions, &windowStart, &windowEnd, &updatedAt)
	if err != nil {
		return behavior.Baseline{}, fmt.Errorf("锁定行为基线: %w", err)
	}
	prior := behavior.Baseline{
		OrganizationID: orgID,
		EndpointID:     endpointID,
		AgentProduct:   agentProduct,
		Role:           role,
		SampleSessions: sampleSessions,
		WindowStart:    windowStart,
		WindowEnd:      windowEnd,
		UpdatedAt:      updatedAt,
	}
	found := sampleSessions > 0 || (len(fast) > 0 && string(fast) != "{}")
	if err := decodeWindow(fast, &prior.Fast); err != nil {
		return behavior.Baseline{}, err
	}
	if err := decodeWindow(slow, &prior.Slow); err != nil {
		return behavior.Baseline{}, err
	}
	if len(latest) > 0 && string(latest) != "{}" {
		var features behavior.Features
		if err := json.Unmarshal(latest, &features); err != nil {
			return behavior.Baseline{}, fmt.Errorf("解析最新行为特征: %w", err)
		}
		prior.Latest = &features
	}

	next, err := mutate(prior, found)
	if err != nil {
		return behavior.Baseline{}, err
	}
	// 作用域身份由存储层固定，mutate 只能更新聚合内容。
	next.OrganizationID = orgID
	next.EndpointID = endpointID
	next.AgentProduct = agentProduct
	next.Role = role
	fast, slow, latest, err = encodeBehaviorWindows(next)
	if err != nil {
		return behavior.Baseline{}, err
	}
	updatedAt = next.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	if _, err := tx.Exec(ctx, `
UPDATE runtime_behavior_baselines
SET fast_window = $5, slow_window = $6, latest_features = $7,
    sample_sessions = $8, window_start = $9, window_end = $10, updated_at = $11
WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product = $3 AND role = $4`,
		orgID, endpointID, agentProduct, role, fast, slow, latest,
		next.SampleSessions, next.WindowStart, next.WindowEnd, updatedAt); err != nil {
		return behavior.Baseline{}, fmt.Errorf("更新行为基线: %w", err)
	}
	if len(sessionIDs) > 0 {
		if _, err := tx.Exec(ctx, `
INSERT INTO runtime_behavior_baseline_sessions (organization_id, session_id, endpoint_id)
SELECT $1, session_id, $2 FROM unnest($3::uuid[]) AS session_id
ON CONFLICT (organization_id, session_id) DO NOTHING`, orgID, endpointID, sessionIDs); err != nil {
			return behavior.Baseline{}, fmt.Errorf("标记行为基线会话: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return behavior.Baseline{}, fmt.Errorf("提交行为基线事务: %w", err)
	}
	next.UpdatedAt = updatedAt
	return next, nil
}

func encodeBehaviorWindows(baseline behavior.Baseline) (fast, slow, latest []byte, err error) {
	fast, err = json.Marshal(baseline.Fast)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("编码 fast 窗口: %w", err)
	}
	slow, err = json.Marshal(baseline.Slow)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("编码 slow 窗口: %w", err)
	}
	latest = []byte("{}")
	if baseline.Latest != nil {
		latest, err = json.Marshal(baseline.Latest)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("编码最新特征: %w", err)
		}
	}
	return fast, slow, latest, nil
}

func (s *Store) GetBehaviorBaseline(ctx context.Context, orgID, endpointID, agentProduct, role string) (behavior.Baseline, bool, error) {
	var baseline behavior.Baseline
	var fast, slow, latest []byte
	err := s.pool.QueryRow(ctx, `
SELECT fast_window, slow_window, latest_features, sample_sessions,
       window_start, window_end, updated_at
FROM runtime_behavior_baselines
WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product = $3 AND role = $4`,
		orgID, endpointID, agentProduct, role).
		Scan(&fast, &slow, &latest, &baseline.SampleSessions,
			&baseline.WindowStart, &baseline.WindowEnd, &baseline.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return behavior.Baseline{}, false, nil
	}
	if err != nil {
		return behavior.Baseline{}, false, fmt.Errorf("读取行为基线: %w", err)
	}
	baseline.OrganizationID = orgID
	baseline.EndpointID = endpointID
	baseline.AgentProduct = agentProduct
	baseline.Role = role
	if err := decodeWindow(fast, &baseline.Fast); err != nil {
		return behavior.Baseline{}, false, err
	}
	if err := decodeWindow(slow, &baseline.Slow); err != nil {
		return behavior.Baseline{}, false, err
	}
	if len(latest) > 0 && string(latest) != "{}" {
		var features behavior.Features
		if err := json.Unmarshal(latest, &features); err != nil {
			return behavior.Baseline{}, false, fmt.Errorf("解析最新行为特征: %w", err)
		}
		baseline.Latest = &features
	}
	return baseline, true, nil
}

// ListBehaviorBaselines 按组织读取基线，可按端点/产品/角色过滤。
func (s *Store) ListBehaviorBaselines(ctx context.Context, orgID string, filter behavior.Filter) ([]behavior.Baseline, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := `
SELECT endpoint_id, agent_product, role, fast_window, slow_window, latest_features,
       sample_sessions, window_start, window_end, updated_at
FROM runtime_behavior_baselines
WHERE organization_id = $1`
	args := []any{orgID}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		query += fmt.Sprintf(" AND endpoint_id = $%d::uuid", len(args))
	}
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		query += fmt.Sprintf(" AND agent_product = $%d", len(args))
	}
	if filter.Role != "" {
		args = append(args, filter.Role)
		query += fmt.Sprintf(" AND role = $%d", len(args))
	}
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY updated_at DESC, endpoint_id, agent_product, role LIMIT $%d", len(args))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("列出行为基线: %w", err)
	}
	defer rows.Close()
	items := make([]behavior.Baseline, 0)
	for rows.Next() {
		var baseline behavior.Baseline
		var fast, slow, latest []byte
		if err := rows.Scan(&baseline.EndpointID, &baseline.AgentProduct, &baseline.Role,
			&fast, &slow, &latest, &baseline.SampleSessions,
			&baseline.WindowStart, &baseline.WindowEnd, &baseline.UpdatedAt); err != nil {
			return nil, fmt.Errorf("扫描行为基线: %w", err)
		}
		baseline.OrganizationID = orgID
		if err := decodeWindow(fast, &baseline.Fast); err != nil {
			return nil, err
		}
		if err := decodeWindow(slow, &baseline.Slow); err != nil {
			return nil, err
		}
		if len(latest) > 0 && string(latest) != "{}" {
			var features behavior.Features
			if err := json.Unmarshal(latest, &features); err != nil {
				return nil, fmt.Errorf("解析最新行为特征: %w", err)
			}
			baseline.Latest = &features
		}
		items = append(items, baseline)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历行为基线: %w", err)
	}
	return items, nil
}

// LoadRecentBehaviorSessions 读取最近尚未聚合的会话及其有界事件投影。
// 只选择非 synthetic 会话，并排除已有 detection findings 的会话；未完成或
// 已处理会话不重复进入基线。
func (s *Store) LoadRecentBehaviorSessions(ctx context.Context, since time.Time, limit int) ([]behavior.SessionSample, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
SELECT s.id::text, s.organization_id::text, s.endpoint_id::text, s.agent_product,
       s.started_at, COALESCE(s.last_event_at, s.started_at)
FROM agent_sessions s
WHERE s.last_event_at IS NOT NULL
  AND s.last_event_at >= $1
  AND s.session_id_source <> 'synthetic'
  AND NOT EXISTS (
    SELECT 1 FROM runtime_detection_findings f
    WHERE f.organization_id = s.organization_id AND f.session_id = s.id
  )
  AND NOT EXISTS (
    SELECT 1 FROM runtime_behavior_baseline_sessions b
    WHERE b.organization_id = s.organization_id AND b.session_id = s.id
  )
ORDER BY s.last_event_at, s.id
LIMIT $2`, since, limit)
	if err != nil {
		return nil, fmt.Errorf("扫描待聚合会话: %w", err)
	}
	samples := make([]behavior.SessionSample, 0, limit)
	byOrg := map[string][]int{}
	index := map[string]int{}
	for rows.Next() {
		var sample behavior.SessionSample
		if err := rows.Scan(&sample.SessionID, &sample.OrganizationID, &sample.EndpointID,
			&sample.AgentProduct, &sample.StartedAt, &sample.LastEventAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("扫描待聚合会话: %w", err)
		}
		index[sample.SessionID] = len(samples)
		byOrg[sample.OrganizationID] = append(byOrg[sample.OrganizationID], len(samples))
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("遍历待聚合会话: %w", err)
	}
	rows.Close()
	if len(samples) == 0 {
		return samples, nil
	}
	// 事件按会话有界读取；多取 1 条用于标记截断，避免无界加载长会话。
	const maxEventsPerSession = 5000
	for orgID, positions := range byOrg {
		ids := make([]string, 0, len(positions))
		for _, pos := range positions {
			ids = append(ids, samples[pos].SessionID)
		}
		eventRows, err := s.pool.Query(ctx, `
SELECT session_id::text, native_event_name, normalized_fields, observed_at, rn
FROM (
  SELECT session_id, native_event_name, normalized_fields, observed_at,
         row_number() OVER (PARTITION BY session_id ORDER BY observed_at, sequence) AS rn
  FROM runtime_events
  WHERE organization_id = $1 AND session_id = ANY($2::uuid[])
) ranked
WHERE rn <= $3
ORDER BY session_id, observed_at, rn`, orgID, ids, maxEventsPerSession+1)
		if err != nil {
			return nil, fmt.Errorf("读取行为会话事件: %w", err)
		}
		for eventRows.Next() {
			var sessionID, name string
			var normalized []byte
			var observedAt time.Time
			var rank int
			if err := eventRows.Scan(&sessionID, &name, &normalized, &observedAt, &rank); err != nil {
				eventRows.Close()
				return nil, fmt.Errorf("扫描行为会话事件: %w", err)
			}
			pos, ok := index[sessionID]
			if !ok {
				continue
			}
			if rank > maxEventsPerSession {
				samples[pos].EventsTruncated = true
				continue
			}
			samples[pos].Events = append(samples[pos].Events, behavior.Event{
				NativeEventName: name,
				Normalized:      normalized,
				ObservedAt:      observedAt,
			})
		}
		if err := eventRows.Err(); err != nil {
			eventRows.Close()
			return nil, fmt.Errorf("遍历行为会话事件: %w", err)
		}
		eventRows.Close()
	}
	return samples, nil
}

// MarkBehaviorSessionsProcessed 记录已进入基线的会话，保证重扫幂等。
func (s *Store) MarkBehaviorSessionsProcessed(ctx context.Context, orgID, endpointID string, sessionIDs []string) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO runtime_behavior_baseline_sessions (organization_id, session_id, endpoint_id)
SELECT $1, session_id, $2 FROM unnest($3::uuid[]) AS session_id
ON CONFLICT (organization_id, session_id) DO NOTHING`, orgID, endpointID, sessionIDs)
	if err != nil {
		return fmt.Errorf("标记行为基线会话: %w", err)
	}
	return nil
}

func decodeWindow(raw []byte, window *behavior.Window) error {
	if len(raw) == 0 || string(raw) == "{}" {
		return nil
	}
	if err := json.Unmarshal(raw, window); err != nil {
		return fmt.Errorf("解析行为窗口: %w", err)
	}
	return nil
}
