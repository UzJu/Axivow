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

// RequestLogEntry is one sealed request log queued for a batch upsert.
type RequestLogEntry struct {
	RequestID  string
	CapturedAt time.Time
	Sealed     []byte
}

// PutBatch upserts many sealed request logs in one round trip. Upserts are
// idempotent, so callers may retry a whole failed batch.
func (p *RequestLogs) PutBatch(ctx context.Context, entries []RequestLogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	now := time.Now().UTC()
	for _, e := range entries {
		at := e.CapturedAt
		if at.IsZero() {
			at = now
		}
		b.Queue(`
INSERT INTO gateway_request_logs (request_id, captured_at, content)
VALUES ($1,$2,$3)
ON CONFLICT (request_id) DO UPDATE SET content = EXCLUDED.content, captured_at = EXCLUDED.captured_at`,
			e.RequestID, at, e.Sealed)
	}
	results := p.pool.SendBatch(ctx, b)
	var firstErr error
	for range entries {
		if _, err := results.Exec(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := results.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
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
