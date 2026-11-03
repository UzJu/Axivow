package postgres

import (
	"context"
	"time"
)

// DeleteExpiredRuntime removes runtime events, alerts, judgments and derived
// session memory past their retention window. Judgments and alerts are removed
// before events so foreign keys never leave orphaned rows. Memory rows are
// independent copies of prompt/tool excerpts, so they must expire even when the
// source events are retained longer.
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
		`DELETE FROM runtime_session_memory_events WHERE retention_until < $1`,
		`DELETE FROM runtime_session_memory_keys WHERE retention_until < $1`,
		`DELETE FROM runtime_session_memory_facets f
		 USING runtime_session_memory m
		 WHERE f.organization_id = m.organization_id
		   AND f.session_id = m.session_id
		   AND m.retention_until < $1`,
		`DELETE FROM runtime_session_memory WHERE retention_until < $1`,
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
