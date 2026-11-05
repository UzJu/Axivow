package persist

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RequestLogs stores the sealed raw request/response of one proxied request.
type RequestLogs struct{ pool *pgxpool.Pool }

func NewRequestLogs(pool *pgxpool.Pool) *RequestLogs { return &RequestLogs{pool: pool} }

func (p *RequestLogs) Put(ctx context.Context, requestID string, at time.Time, sealed []byte) error {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := p.pool.Exec(ctx, `
INSERT INTO gateway_request_logs (request_id, captured_at, content)
VALUES ($1,$2,$3)
ON CONFLICT (request_id) DO UPDATE SET content = EXCLUDED.content, captured_at = EXCLUDED.captured_at`,
		requestID, at, sealed)
	return err
}

func (p *RequestLogs) Get(ctx context.Context, requestID string) ([]byte, bool, error) {
	var payload []byte
	err := p.pool.QueryRow(ctx,
		`SELECT content FROM gateway_request_logs WHERE request_id = $1`, requestID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return payload, true, nil
}
