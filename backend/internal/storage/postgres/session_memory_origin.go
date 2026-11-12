package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/eventsemantics"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// verifyKeyOrigins 在读取端重新核对 user_goal / constraint 标记的源事件：
// 同组织、同会话、不晚于 cutoff、且共享来源规则确认是真实用户输入。
// 任一条件不成立就剔除该键并返回 memory_origin_unverified，不能只信
// Key.Source=prompt 或历史 Kind=user_goal。其它类型（deny/sensitive/tool_error）
// 是风险证据，不需要用户地位，保持原样。
func (s *Store) verifyKeyOrigins(ctx context.Context, orgID, sessionID string, keys []memory.Key, cutoff time.Time) ([]memory.Key, []string, error) {
	var targets []memory.Key
	ids := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if key.Kind != memory.KindUserGoal && key.Kind != memory.KindConstraint {
			continue
		}
		targets = append(targets, key)
		if !seen[key.EventID] {
			seen[key.EventID] = true
			ids = append(ids, key.EventID)
		}
	}
	if len(targets) == 0 {
		return keys, nil, nil
	}

	type sourceRow struct {
		eventID    string
		product    string
		name       string
		normalized []byte
		observed   time.Time
	}
	sources := make(map[string]sourceRow, len(ids))
	rows, err := s.pool.Query(ctx, `
SELECT event_id, agent_product, native_event_name, normalized_fields, observed_at
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2 AND event_id = ANY($3)`, orgID, sessionID, ids)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var row sourceRow
		if err := rows.Scan(&row.eventID, &row.product, &row.name, &row.normalized, &row.observed); err != nil {
			rows.Close()
			return nil, nil, err
		}
		sources[row.eventID] = row
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()

	verified := make(map[string]bool, len(sources))
	for eventID, row := range sources {
		if row.observed.After(cutoff) {
			continue
		}
		var fields map[string]any
		if len(row.normalized) > 0 {
			if err := json.Unmarshal(row.normalized, &fields); err != nil {
				continue
			}
		}
		if eventsemantics.Classify(row.product, row.name, fields).UserIntent {
			verified[eventID] = true
		}
	}

	out := make([]memory.Key, 0, len(keys))
	dropped := false
	for _, key := range keys {
		if (key.Kind == memory.KindUserGoal || key.Kind == memory.KindConstraint) && !verified[key.EventID] {
			dropped = true
			continue
		}
		out = append(out, key)
	}
	if !dropped {
		return out, nil, nil
	}
	return out, []string{"memory_origin_unverified"}, nil
}
