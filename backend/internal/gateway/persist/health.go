package persist

import (
	"context"
	"math"
	"time"
)

// Health is the gateway usage/health projection for the console. Every field is
// derived from the columns the Backend actually stores; it is not an exact
// detection-coverage measurement. In particular:
//   - inspected/unchecked are inferred from whether a trace carries an
//     "inspect" span (a request with no inspectable body also has no span);
//   - parse_failed/skipped_large count gateway_audit events, not traces;
//   - success_rate counts numeric 2xx/3xx statuses only, so blocked/error
//     responses lower it.
//
// The console labels these values as derived rather than measured coverage.
type Health struct {
	Requests    int64          `json:"requests"`
	SuccessRate float64        `json:"success_rate"`
	P50MS       int64          `json:"p50_ms"`
	P95MS       int64          `json:"p95_ms"`
	P99MS       int64          `json:"p99_ms"`
	Latency     LatencyHealth  `json:"latency"`
	Coverage    Coverage       `json:"coverage"`
	Pipeline    PipelineHealth `json:"pipeline"`
}

// LatencyHealth averages the durations recorded in trace spans.
type LatencyHealth struct {
	InspectAvgMS  float64 `json:"inspect_avg_ms"`
	UpstreamAvgMS float64 `json:"upstream_avg_ms"`
	StreamAvgMS   float64 `json:"stream_avg_ms"`
}

// Coverage is a derived view of inspection coverage, see Health.
type Coverage struct {
	Inspected    int64 `json:"inspected"`
	Unchecked    int64 `json:"unchecked"`
	ParseFailed  int64 `json:"parse_failed"`
	SkippedLarge int64 `json:"skipped_large"`
}

// PipelineHealth counts policy blocks and upstream 5xx responses.
type PipelineHealth struct {
	Blocked int64 `json:"blocked"`
	Errors  int64 `json:"errors"`
}

// Health aggregates gateway health metrics since from for the bound
// organization.
func (p *Traces) Health(ctx context.Context, from time.Time) (Health, error) {
	orgID, err := p.org.required()
	if err != nil {
		return Health{}, err
	}
	var h Health
	err = p.pool.QueryRow(ctx, `
SELECT count(*),
       COALESCE(count(*) FILTER (WHERE status ~ '^[23][0-9][0-9]$')::float8 / NULLIF(count(*), 0), 0),
       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms), 0)::bigint,
       COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms), 0)::bigint,
       COALESCE(percentile_cont(0.99) WITHIN GROUP (ORDER BY latency_ms), 0)::bigint,
       count(*) FILTER (WHERE status = 'blocked'),
       count(*) FILTER (WHERE status ~ '^5[0-9][0-9]$'),
       count(*) FILTER (WHERE CASE WHEN jsonb_typeof(spans) = 'array'
           THEN EXISTS (SELECT 1 FROM jsonb_array_elements(spans) AS s WHERE s->>'name' = 'inspect')
           ELSE false END)
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2`, orgID, from).
		Scan(&h.Requests, &h.SuccessRate, &h.P50MS, &h.P95MS, &h.P99MS,
			&h.Pipeline.Blocked, &h.Pipeline.Errors, &h.Coverage.Inspected)
	if err != nil {
		return Health{}, err
	}
	h.SuccessRate = round1(h.SuccessRate)
	h.Coverage.Unchecked = h.Requests - h.Coverage.Inspected
	if h.Coverage.Unchecked < 0 {
		h.Coverage.Unchecked = 0
	}

	err = p.pool.QueryRow(ctx, `
SELECT COALESCE(avg((s->>'duration_ms')::float8) FILTER (WHERE s->>'name' = 'inspect'), 0),
       COALESCE(avg((s->>'duration_ms')::float8) FILTER (WHERE s->>'name' = 'upstream'), 0),
       COALESCE(avg((s->>'duration_ms')::float8) FILTER (WHERE s->>'name' = 'stream'), 0)
FROM gateway_traces t
CROSS JOIN LATERAL jsonb_array_elements(
    CASE WHEN jsonb_typeof(t.spans) = 'array' THEN t.spans ELSE '[]'::jsonb END) AS s
WHERE t.organization_id = $1 AND t.started_at >= $2`, orgID, from).
		Scan(&h.Latency.InspectAvgMS, &h.Latency.UpstreamAvgMS, &h.Latency.StreamAvgMS)
	if err != nil {
		return Health{}, err
	}
	h.Latency.InspectAvgMS = round1(h.Latency.InspectAvgMS)
	h.Latency.UpstreamAvgMS = round1(h.Latency.UpstreamAvgMS)
	h.Latency.StreamAvgMS = round1(h.Latency.StreamAvgMS)

	err = p.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE payload->>'action' = 'parse_failed'),
       count(*) FILTER (WHERE payload->>'action' = 'skipped_large_body')
FROM gateway_audit WHERE organization_id = $1 AND occurred_at >= $2`, orgID, from).
		Scan(&h.Coverage.ParseFailed, &h.Coverage.SkippedLarge)
	if err != nil {
		return Health{}, err
	}
	return h, nil
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
