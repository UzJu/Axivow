package persist

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// Query returns newest-first traces using keyset pagination. When q.Cursor is
// set the scan is bounded by (started_at, id) < cursor instead of OFFSET, so
// deep pages stay cheap on the daily-partitioned table. Offset is still honored
// for older clients that have not switched to cursors.
func (p *Traces) Query(ctx context.Context, q trace.Query) (trace.Page, error) {
	orgID, err := p.org.required()
	if err != nil {
		return trace.Page{}, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	args := []any{orgID, q.From, q.To, q.AppID, q.Model}
	where := `organization_id = $1
  AND started_at >= $2 AND started_at <= $3
  AND ($4 = '' OR app_id = $4)
  AND ($5 = '' OR model = $5)`

	if q.Cursor != "" {
		at, id, err := trace.DecodeCursor(q.Cursor)
		if err != nil {
			return trace.Page{}, err
		}
		args = append(args, at, id)
		where += fmt.Sprintf(" AND (started_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}

	// Fetch one extra row to report has_more without a count(*) over 50M/day.
	args = append(args, limit+1)
	query := `SELECT id, session_id, app_id, model, status, started_at, latency_ms, ttft_ms, input_tokens, output_tokens, spans, findings
FROM gateway_traces
WHERE ` + where + `
ORDER BY started_at DESC, id DESC
LIMIT $` + fmt.Sprint(len(args))
	if q.Cursor == "" && q.Offset > 0 {
		args = append(args, q.Offset)
		query += fmt.Sprintf(" OFFSET $%d", len(args))
	}

	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return trace.Page{}, err
	}
	defer rows.Close()
	items := make([]trace.Trace, 0, limit+1)
	for rows.Next() {
		var t trace.Trace
		var spans, findings []byte
		if err := rows.Scan(&t.ID, &t.SessionID, &t.AppID, &t.Model, &t.Status, &t.StartedAt,
			&t.LatencyMS, &t.TTFTMS, &t.InputTokens, &t.OutputTokens, &spans, &findings); err != nil {
			return trace.Page{}, err
		}
		_ = json.Unmarshal(spans, &t.Spans)
		_ = json.Unmarshal(findings, &t.Findings)
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return trace.Page{}, err
	}

	page := trace.Page{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.HasMore = true
		last := page.Items[len(page.Items)-1]
		page.NextCursor = trace.EncodeCursor(last.StartedAt, last.ID)
	}
	return page, nil
}
