package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const (
	sensitiveEventDefaultLimit = 100
	sensitiveEventMaxLimit     = 500
)

// dlpMetadata 是 Agent 写入 normalized_fields._axivow_dlp 的脱敏元数据。
type dlpMetadata struct {
	Categories []string `json:"categories"`
	Scrubbed   bool     `json:"scrubbed"`
	Applied    bool     `json:"applied"`
}

// ListSensitiveEvents 查询带 `_axivow_dlp` 元数据的运行时事件。
func (s *Store) ListSensitiveEvents(ctx context.Context, orgID string, filter runtime.SensitiveEventFilter) ([]runtime.SensitiveEvent, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = sensitiveEventDefaultLimit
	}
	if limit > sensitiveEventMaxLimit {
		limit = sensitiveEventMaxLimit
	}

	q := `SELECT e.event_id, e.endpoint_id, COALESCE(en.hostname,''), e.agent_product,
       COALESCE(s.native_session_id,''), e.native_event_name,
       e.normalized_fields->'_axivow_dlp', e.observed_at
FROM runtime_events e
LEFT JOIN endpoints en ON en.id = e.endpoint_id
LEFT JOIN agent_sessions s ON s.id = e.session_id
WHERE e.organization_id = $1 AND e.normalized_fields ? '_axivow_dlp'`
	args := []any{orgID}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		q += fmt.Sprintf(` AND e.endpoint_id = $%d`, len(args))
	}
	if filter.Category != "" {
		args = append(args, filter.Category)
		q += fmt.Sprintf(` AND e.normalized_fields->'_axivow_dlp'->'categories' ? ($%d::text)`, len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY e.observed_at DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.SensitiveEvent
	for rows.Next() {
		var e runtime.SensitiveEvent
		var meta []byte
		if err := rows.Scan(&e.EventID, &e.EndpointID, &e.Hostname, &e.AgentProduct,
			&e.SessionID, &e.NativeEventName, &meta, &e.ObservedAt); err != nil {
			return nil, err
		}
		e.Categories = []string{}
		// 元数据损坏时保留事件行，只把 categories 置空。
		var parsed dlpMetadata
		if len(meta) > 0 {
			if err := json.Unmarshal(meta, &parsed); err == nil {
				if parsed.Categories != nil {
					e.Categories = parsed.Categories
				}
				e.Scrubbed = parsed.Scrubbed
				e.Applied = parsed.Applied
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
