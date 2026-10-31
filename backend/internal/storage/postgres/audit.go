package postgres

import (
	"context"
	"encoding/json"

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
