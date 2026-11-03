package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// sessionSortKey resolves the recent-order sort key
// COALESCE(last_event_at, started_at) of the session referenced by a cursor.
// Unknown ids and values that are not valid UUIDs are runtime.ErrInvalidCursor
// so the HTTP layer can answer 400 instead of 500.
func (s *Store) sessionSortKey(ctx context.Context, orgID, sessionID string) (time.Time, error) {
	var sortAt time.Time
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(last_event_at, started_at)
FROM agent_sessions WHERE organization_id = $1 AND id = $2`, orgID, sessionID).Scan(&sortAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, runtime.ErrInvalidCursor
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return time.Time{}, runtime.ErrInvalidCursor
		}
		return time.Time{}, err
	}
	return sortAt, nil
}
