// Package persist holds the PostgreSQL adapters for gateway data. It is linked
// only into the Backend; the gateway data plane must not import pgx.
package persist

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type Traces struct {
	pool *pgxpool.Pool
	org  orgScope
}

func NewTraces(pool *pgxpool.Pool) *Traces { return &Traces{pool: pool} }

// SetOrganizationID binds the store to one organization. Every write stamps
// organization_id and every query filters on it; without a binding the store
// refuses to read or write rather than returning cross-organization data.
func (p *Traces) SetOrganizationID(id string) { p.org.Set(id) }

const insertTraceSQL = `
INSERT INTO gateway_traces (organization_id, id, session_id, app_id, model, status, started_at, latency_ms, ttft_ms, input_tokens, output_tokens, spans, findings)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
ON CONFLICT (id, started_at) DO NOTHING`

// traceJSON encodes spans/findings for the NOT NULL jsonb columns, normalizing
// nil slices to empty arrays.
func traceJSON(t trace.Trace) (spans, findings []byte) {
	spans, _ = json.Marshal(t.Spans)
	findings, _ = json.Marshal(t.Findings)
	if string(spans) == "null" {
		spans = []byte("[]")
	}
	if string(findings) == "null" {
		findings = []byte("[]")
	}
	return spans, findings
}

func (p *Traces) Write(ctx context.Context, t trace.Trace) error {
	orgID, err := p.org.required()
	if err != nil {
		return err
	}
	spans, findings := traceJSON(t)
	_, err = p.pool.Exec(ctx, insertTraceSQL,
		orgID, t.ID, t.SessionID, t.AppID, t.Model, t.Status, t.StartedAt, t.LatencyMS, t.TTFTMS, t.InputTokens, t.OutputTokens, spans, findings)
	return err
}

// WriteBatch inserts many trace rows in one round trip. Duplicate
// (id, started_at) pairs are ignored, so callers may retry a whole batch; a
// conflict in one row does not affect the others. Any failed statement is
// reported.
func (p *Traces) WriteBatch(ctx context.Context, batch []trace.Trace) error {
	orgID, err := p.org.required()
	if err != nil {
		return err
	}
	if len(batch) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, t := range batch {
		spans, findings := traceJSON(t)
		b.Queue(insertTraceSQL,
			orgID, t.ID, t.SessionID, t.AppID, t.Model, t.Status, t.StartedAt, t.LatencyMS, t.TTFTMS, t.InputTokens, t.OutputTokens, spans, findings)
	}
	return runBatch(ctx, p.pool, b, len(batch))
}

// The conflict key stays (trace_id, created_at); the update is refused when
// the existing row belongs to another organization so a colliding trace id
// can never rewrite another tenant's captured body.
const upsertTraceContentSQL = `
INSERT INTO gateway_trace_content (organization_id, trace_id, created_at, content)
VALUES ($1,$2,$3,$4)
ON CONFLICT (trace_id, created_at) DO UPDATE SET content = EXCLUDED.content
WHERE gateway_trace_content.organization_id = EXCLUDED.organization_id`

// runBatch sends b and drains all results, returning the first error observed.
func runBatch(ctx context.Context, pool *pgxpool.Pool, b *pgx.Batch, n int) error {
	results := pool.SendBatch(ctx, b)
	var firstErr error
	for i := 0; i < n; i++ {
		if _, err := results.Exec(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := results.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// PutContent stores captured request/response bodies for a captured trace.
// payload must already be encrypted (upstream.Seal); the Backend never writes
// plaintext bodies to gateway_trace_content.
func (p *Traces) PutContent(ctx context.Context, traceID string, at time.Time, payload []byte) error {
	orgID, err := p.org.required()
	if err != nil {
		return err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err = p.pool.Exec(ctx, upsertTraceContentSQL, orgID, traceID, at, payload)
	return err
}

// TraceContentEntry is one sealed captured body queued for a batch upsert.
type TraceContentEntry struct {
	TraceID string
	At      time.Time
	Payload []byte
}

// PutContentBatch stores many sealed captured bodies in one round trip.
// Upserts are idempotent, so callers may retry a whole failed batch.
func (p *Traces) PutContentBatch(ctx context.Context, entries []TraceContentEntry) error {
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
		at := e.At
		if at.IsZero() {
			at = now
		}
		b.Queue(upsertTraceContentSQL, orgID, e.TraceID, at, e.Payload)
	}
	return runBatch(ctx, p.pool, b, len(entries))
}

// GetContent returns the captured content for a trace owned by the bound
// organization. A trace id owned by another organization reads as not found.
func (p *Traces) GetContent(ctx context.Context, traceID string) ([]byte, bool, error) {
	orgID, err := p.org.required()
	if err != nil {
		return nil, false, err
	}
	var payload []byte
	err = p.pool.QueryRow(ctx, `
SELECT content FROM gateway_trace_content WHERE organization_id = $1 AND trace_id = $2
ORDER BY created_at DESC LIMIT 1`, orgID, traceID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return payload, true, nil
}

// PurgeContent deletes captured bodies older than before for the bound
// organization. Deletion runs in bounded batches so an overdue backlog never
// holds one long transaction; the caller (Backend API) repeats the job hourly.
// Returns rows deleted.
func (p *Traces) PurgeContent(ctx context.Context, before time.Time) (int64, error) {
	orgID, err := p.org.required()
	if err != nil {
		return 0, err
	}
	const batchSize = 2000
	// Cap the work per run so one invocation cannot drown the database after a
	// long outage; the next hourly run continues where this one stopped.
	const maxBatches = 50
	var total int64
	for i := 0; i < maxBatches; i++ {
		tag, err := p.pool.Exec(ctx, `
DELETE FROM gateway_trace_content
WHERE (organization_id, trace_id, created_at) IN (
    SELECT organization_id, trace_id, created_at FROM gateway_trace_content
    WHERE organization_id = $1 AND created_at < $2 ORDER BY created_at LIMIT $3
)`, orgID, before, batchSize)
		if err != nil {
			return total, err
		}
		n := tag.RowsAffected()
		total += n
		if n < batchSize {
			break
		}
	}
	return total, nil
}

// SeriesPoint is one hourly usage bucket.
type SeriesPoint struct {
	Bucket   time.Time `json:"bucket"`
	Requests int64     `json:"requests"`
	Blocked  int64     `json:"blocked"`
	Tokens   int64     `json:"tokens"`
	TTFTMS   int64     `json:"ttft_ms"`
}

// ModelUsage aggregates token usage per model.
type ModelUsage struct {
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

func (p *Traces) Series(ctx context.Context, from time.Time) ([]SeriesPoint, error) {
	orgID, err := p.org.required()
	if err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
SELECT date_trunc('hour', started_at) AS bucket,
       count(*),
       count(*) FILTER (WHERE status = 'blocked'),
       COALESCE(sum(input_tokens + output_tokens), 0),
       COALESCE(avg(ttft_ms) FILTER (WHERE ttft_ms > 0), 0)::bigint
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2
GROUP BY 1 ORDER BY 1`, orgID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SeriesPoint
	for rows.Next() {
		var s SeriesPoint
		if err := rows.Scan(&s.Bucket, &s.Requests, &s.Blocked, &s.Tokens, &s.TTFTMS); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (p *Traces) Models(ctx context.Context, from time.Time) ([]ModelUsage, error) {
	orgID, err := p.org.required()
	if err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
SELECT COALESCE(NULLIF(model, ''), 'unknown') AS model,
       count(*),
       COALESCE(sum(input_tokens + output_tokens), 0)
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2
GROUP BY 1 ORDER BY 3 DESC LIMIT 12`, orgID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelUsage
	for rows.Next() {
		var m ModelUsage
		if err := rows.Scan(&m.Model, &m.Requests, &m.Tokens); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type Events struct {
	pool *pgxpool.Pool
	org  orgScope
}

func NewEvents(pool *pgxpool.Pool) *Events { return &Events{pool: pool} }

// SetOrganizationID binds ingested findings to one organization.
func (p *Events) SetOrganizationID(id string) { p.org.Set(id) }

// WriteRuntime writes a gateway finding into runtime_events with
// source='gateway'; endpoint_id is null for gateway traffic. The organization
// comes from the store binding; an explicit orgID that disagrees with the
// binding is rejected.
func (p *Events) WriteRuntime(ctx context.Context, orgID string, ev events.Event) error {
	orgID, err := p.org.resolve(orgID)
	if err != nil {
		return err
	}
	fields := map[string]any{
		"_axivow_dlp": map[string]any{
			"categories": ev.Categories,
			"applied":    ev.Decision == "redact",
		},
		"_axivow_gateway": map[string]any{
			"trace_id":  ev.TraceID,
			"app_id":    ev.AppID,
			"model":     ev.Model,
			"direction": ev.Direction,
			"decision":  ev.Decision,
		},
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, event_id, sequence, agent_product, surface,
   native_event_name, normalized_fields, observed_at, source)
VALUES ($1,$2,NULL,$3,0,'ai-gateway','gateway','GatewayRequest',$4,$5,'gateway')
ON CONFLICT (organization_id, source, installation_id, event_id) DO NOTHING`,
		orgID, "gateway:"+orgID, ev.TraceID+":"+ev.Direction, raw, ev.ObservedAt)
	return err
}
