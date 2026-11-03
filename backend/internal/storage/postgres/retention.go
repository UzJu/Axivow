package postgres

import (
	"context"
	"time"
)

// DeleteExpiredRuntime removes runtime events, alerts and judgments past their
// retention window. Judgments and alerts are removed before events so foreign
// keys never leave orphaned rows.
func (s *Store) DeleteExpiredRuntime(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var total int64
	for _, query := range []string{
		`DELETE FROM runtime_judgments WHERE retention_until < $1`,
		`DELETE FROM runtime_alerts WHERE retention_until < $1`,
		`DELETE FROM runtime_events WHERE retention_until < $1`,
	} {
		tag, err := tx.Exec(ctx, query, now)
		if err != nil {
			return 0, err
		}
		total += tag.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}
