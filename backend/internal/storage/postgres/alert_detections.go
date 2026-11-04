package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ListAlertDetections returns the immutable detection instances attached to an
// alert, newest first. The alert id is scoped by organization so a caller can
// never read another tenant's detection history.
func (s *Store) ListAlertDetections(ctx context.Context, orgID, alertID string, limit int) ([]runtime.AlertDetectionEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
SELECT id::text, alert_id::text, COALESCE(judgment_id::text, ''),
       detection_name, category, severity, shadow, reason, created_at
FROM runtime_alert_detections
WHERE organization_id = $1 AND alert_id = $2
ORDER BY created_at DESC, id DESC
LIMIT $3`, orgID, alertID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]runtime.AlertDetectionEvent, 0, limit)
	for rows.Next() {
		var item runtime.AlertDetectionEvent
		if err := rows.Scan(&item.ID, &item.AlertID, &item.JudgmentID,
			&item.DetectionName, &item.Category, &item.Severity,
			&item.Shadow, &item.Reason, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
