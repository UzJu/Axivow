package trace

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PG persists traces in partitioned PostgreSQL tables.
type PG struct{ pool *pgxpool.Pool }

func NewPG(pool *pgxpool.Pool) *PG { return &PG{pool: pool} }

func (p *PG) Write(ctx context.Context, t Trace) error {
	spans, _ := json.Marshal(t.Spans)
	_, err := p.pool.Exec(ctx, `
INSERT INTO gateway_traces (id, session_id, app_id, model, status, started_at, latency_ms, ttft_ms, input_tokens, output_tokens, spans)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT (id, started_at) DO NOTHING`,
		t.ID, t.SessionID, t.AppID, t.Model, t.Status, t.StartedAt, t.LatencyMS, t.TTFTMS, t.InputTokens, t.OutputTokens, spans)
	return err
}

func (p *PG) Query(ctx context.Context, q Query) ([]Trace, error) {
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := p.pool.Query(ctx, `
SELECT id, session_id, app_id, model, status, started_at, latency_ms, ttft_ms, input_tokens, output_tokens, spans
FROM gateway_traces
WHERE started_at >= $1 AND started_at <= $2
  AND ($3 = '' OR app_id = $3)
  AND ($4 = '' OR model = $4)
ORDER BY started_at DESC LIMIT $5`, q.From, q.To, q.AppID, q.Model, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Trace
	for rows.Next() {
		var t Trace
		var spans []byte
		if err := rows.Scan(&t.ID, &t.SessionID, &t.AppID, &t.Model, &t.Status, &t.StartedAt,
			&t.LatencyMS, &t.TTFTMS, &t.InputTokens, &t.OutputTokens, &spans); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(spans, &t.Spans)
		out = append(out, t)
	}
	return out, rows.Err()
}
