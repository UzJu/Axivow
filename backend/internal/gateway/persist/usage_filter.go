package persist

import (
	"context"
	"time"
)

// UsageFilter narrows the usage projections to one app, model, calling key
// and/or upstream provider. Empty values keep that dimension unfiltered.
// Key/provider are written onto gateway_traces by the data plane; rows from
// before the dimension columns (or pass-through requests without a virtual
// key) carry empty values and are excluded by an explicit key/provider filter.
type UsageFilter struct {
	AppID    string
	Model    string
	KeyID    string
	Provider string
}

// SeriesFiltered is Series narrowed to the optional dimensions.
func (p *Traces) SeriesFiltered(ctx context.Context, from time.Time, f UsageFilter) ([]SeriesPoint, error) {
	orgID, err := p.org.required()
	if err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
SELECT date_trunc('hour', started_at) AS bucket,
       count(*),
       count(*) FILTER (WHERE status = 'blocked'),
       COALESCE(sum(input_tokens + output_tokens), 0),
       COALESCE(sum(input_tokens), 0),
       COALESCE(sum(output_tokens), 0),
       COALESCE(avg(ttft_ms) FILTER (WHERE ttft_ms > 0), 0)::bigint
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2
  AND ($3 = '' OR app_id = $3)
  AND ($4 = '' OR model = $4)
  AND ($5 = '' OR key_id = $5)
  AND ($6 = '' OR provider = $6)
GROUP BY 1 ORDER BY 1`, orgID, from, f.AppID, f.Model, f.KeyID, f.Provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SeriesPoint
	for rows.Next() {
		var s SeriesPoint
		if err := rows.Scan(&s.Bucket, &s.Requests, &s.Blocked, &s.Tokens,
			&s.InputTokens, &s.OutputTokens, &s.TTFTMS); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ModelsFiltered is Models narrowed to the optional dimensions.
func (p *Traces) ModelsFiltered(ctx context.Context, from time.Time, f UsageFilter) ([]ModelUsage, error) {
	orgID, err := p.org.required()
	if err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
SELECT COALESCE(NULLIF(model, ''), 'unknown') AS model,
       count(*),
       COALESCE(sum(input_tokens + output_tokens), 0),
       COALESCE(sum(input_tokens), 0),
       COALESCE(sum(output_tokens), 0)
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2
  AND ($3 = '' OR app_id = $3)
  AND ($4 = '' OR model = $4)
  AND ($5 = '' OR key_id = $5)
  AND ($6 = '' OR provider = $6)
GROUP BY 1 ORDER BY 3 DESC LIMIT 12`, orgID, from, f.AppID, f.Model, f.KeyID, f.Provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelUsage
	for rows.Next() {
		var m ModelUsage
		if err := rows.Scan(&m.Model, &m.Requests, &m.Tokens,
			&m.InputTokens, &m.OutputTokens); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
