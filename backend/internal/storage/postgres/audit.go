package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

func (s *Store) AppendAudit(ctx context.Context, orgID string, rec audit.Record) error {
	var diff []byte
	if rec.Diff != nil {
		b, err := json.Marshal(rec.Diff)
		if err != nil {
			return err
		}
		diff = b
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO audit_records
  (organization_id, actor_id, actor_type, action, target_type, target_id, request_id, result, diff)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		orgID, rec.ActorID, rec.ActorType, rec.Action, rec.TargetType, rec.TargetID,
		rec.RequestID, rec.Result, diff)
	return err
}

func (s *Store) ListAuditRecords(ctx context.Context, orgID, cursor string, limit int) ([]audit.Record, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, organization_id, actor_id, actor_type, action, target_type, target_id, request_id, result, diff, created_at
FROM audit_records WHERE organization_id = $1`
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
	var out []audit.Record
	for rows.Next() {
		var r audit.Record
		var diff []byte
		if err := rows.Scan(&r.ID, &r.OrgID, &r.ActorID, &r.ActorType, &r.Action, &r.TargetType, &r.TargetID, &r.RequestID, &r.Result, &diff, &r.CreatedAt); err != nil {
			return nil, "", err
		}
		if len(diff) > 0 {
			_ = json.Unmarshal(diff, &r.Diff)
		}
		out = append(out, r)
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
