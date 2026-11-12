package persist

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RequestLogs stores the sealed raw request/response of one proxied request.
type RequestLogs struct {
	pool *pgxpool.Pool
	org  orgScope
}

func NewRequestLogs(pool *pgxpool.Pool) *RequestLogs { return &RequestLogs{pool: pool} }

// SetOrganizationID binds the store to one organization. Writes stamp
// organization_id and reads filter on it.
func (p *RequestLogs) SetOrganizationID(id string) { p.org.Set(id) }

// The request_id primary key stays global; the conflict update is refused when
// the existing row belongs to another organization so a colliding id can never
// overwrite another tenant's captured request.
const upsertRequestLogSQL = `
INSERT INTO gateway_request_logs (organization_id, request_id, captured_at, content)
VALUES ($1,$2,$3,$4)
ON CONFLICT (request_id) DO UPDATE SET content = EXCLUDED.content, captured_at = EXCLUDED.captured_at
WHERE gateway_request_logs.organization_id = EXCLUDED.organization_id`

func (p *RequestLogs) Put(ctx context.Context, requestID string, at time.Time, sealed []byte) error {
	orgID, err := p.org.required()
	if err != nil {
		return err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err = p.pool.Exec(ctx, upsertRequestLogSQL, orgID, requestID, at, sealed)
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
	orgID, err := p.org.required()
	if err != nil {
		return err
	}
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
		b.Queue(upsertRequestLogSQL, orgID, e.RequestID, at, e.Sealed)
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

// Get returns the sealed request log only when it belongs to the bound
// organization; a request id owned by another organization reads as not found.
func (p *RequestLogs) Get(ctx context.Context, requestID string) ([]byte, bool, error) {
	orgID, err := p.org.required()
	if err != nil {
		return nil, false, err
	}
	var payload []byte
	err = p.pool.QueryRow(ctx,
		`SELECT content FROM gateway_request_logs WHERE organization_id = $1 AND request_id = $2`, orgID, requestID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return payload, true, nil
}
