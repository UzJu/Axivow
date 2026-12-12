package postgres

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// SessionCoverageGaps returns real-loss coverage-gap events that were never
// bound to this session but could have removed evidence from its window:
// machine-level gaps (empty os_user_id) on the same endpoint, or user-scoped
// gaps for the session's OS user, observed between the session start and its
// last event (plus a bounded reporting grace). The current session's own gap
// events are excluded; callers still re-classify every row, so a gap whose
// reason is informational never blocks a verdict.
func (s *Store) SessionCoverageGaps(ctx context.Context, orgID, sessionID string, until time.Time) ([]runtime.StoredEvent, error) {
	rows, err := s.pool.Query(ctx, `
WITH s AS (
  SELECT id, endpoint_id, os_user_id, started_at,
         COALESCE(last_event_at, started_at) AS last_at
  FROM agent_sessions
  WHERE organization_id = $1 AND id = $2
)
SELECT e.event_id, e.sequence, e.agent_product, e.surface, e.native_event_name,
       e.normalized_fields, e.observed_at
FROM runtime_events e
JOIN s ON e.endpoint_id = s.endpoint_id
WHERE e.organization_id = $1
  AND (e.session_id IS NULL OR e.session_id <> s.id)
  AND (e.os_user_id = '' OR e.os_user_id = s.os_user_id)
  AND e.native_event_name IN ('AxivowCoverageGap', 'spool.skipped', 'spool.ack_rejected')
  AND e.observed_at >= s.started_at - interval '10 seconds'
  AND e.observed_at <= GREATEST(s.last_at, COALESCE($3, s.last_at)) + interval '60 seconds'
ORDER BY e.observed_at ASC
LIMIT 100`, orgID, sessionID, nullableTime(until))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.StoredEvent
	for rows.Next() {
		var event runtime.StoredEvent
		if err := rows.Scan(&event.EventID, &event.Sequence, &event.AgentProduct,
			&event.Surface, &event.NativeEventName, &event.Normalized, &event.ObservedAt); err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
