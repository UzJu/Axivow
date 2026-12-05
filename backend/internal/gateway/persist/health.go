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
	// One pass over the window computes the request/pipeline counters, the exact
	// latency percentiles and the per-span duration sums. The span JSON is
	// expanded once per trace in a lateral aggregate; the previous shape scanned
	// the same traces a second time just for the averages.
	var inspectCount, upstreamCount, streamCount int64
	var inspectMS, upstreamMS, streamMS float64
	err = p.pool.QueryRow(ctx, `
SELECT count(*),
       COALESCE(count(*) FILTER (WHERE status ~ '^[23][0-9][0-9]$')::float8 / NULLIF(count(*), 0), 0),
       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms), 0)::bigint,
       COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms), 0)::bigint,
       COALESCE(percentile_cont(0.99) WITHIN GROUP (ORDER BY latency_ms), 0)::bigint,
       count(*) FILTER (WHERE status = 'blocked'),
       count(*) FILTER (WHERE status ~ '^5[0-9][0-9]$'),
       count(*) FILTER (WHERE spans.inspect_spans > 0),
       COALESCE(sum(spans.inspect_ms), 0),
       COALESCE(sum(spans.inspect_count), 0),
       COALESCE(sum(spans.upstream_ms), 0),
       COALESCE(sum(spans.upstream_count), 0),
       COALESCE(sum(spans.stream_ms), 0),
       COALESCE(sum(spans.stream_count), 0)
FROM gateway_traces t
LEFT JOIN LATERAL (
    SELECT count(*) FILTER (WHERE x->>'name' = 'inspect') AS inspect_spans,
           count((x->>'duration_ms')::float8) FILTER (WHERE x->>'name' = 'inspect') AS inspect_count,
           sum((x->>'duration_ms')::float8) FILTER (WHERE x->>'name' = 'inspect') AS inspect_ms,
           count((x->>'duration_ms')::float8) FILTER (WHERE x->>'name' = 'upstream') AS upstream_count,
           sum((x->>'duration_ms')::float8) FILTER (WHERE x->>'name' = 'upstream') AS upstream_ms,
           count((x->>'duration_ms')::float8) FILTER (WHERE x->>'name' = 'stream') AS stream_count,
           sum((x->>'duration_ms')::float8) FILTER (WHERE x->>'name' = 'stream') AS stream_ms
    FROM jsonb_array_elements(
        CASE WHEN jsonb_typeof(t.spans) = 'array' THEN t.spans ELSE '[]'::jsonb END) AS x
) spans ON true
WHERE t.organization_id = $1 AND t.started_at >= $2`, orgID, from).
		Scan(&h.Requests, &h.SuccessRate, &h.P50MS, &h.P95MS, &h.P99MS,
			&h.Pipeline.Blocked, &h.Pipeline.Errors, &h.Coverage.Inspected,
			&inspectMS, &inspectCount, &upstreamMS, &upstreamCount, &streamMS, &streamCount)
	if err != nil {
		return Health{}, err
	}
	h.SuccessRate = round1(h.SuccessRate)
	h.Coverage.Unchecked = h.Requests - h.Coverage.Inspected
	if h.Coverage.Unchecked < 0 {
		h.Coverage.Unchecked = 0
	}

	h.Latency.InspectAvgMS = round1(avgOrZero(inspectMS, inspectCount))
	h.Latency.UpstreamAvgMS = round1(avgOrZero(upstreamMS, upstreamCount))
	h.Latency.StreamAvgMS = round1(avgOrZero(streamMS, streamCount))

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

// avgOrZero divides the aggregated duration sum by its non-null sample count.
func avgOrZero(sum float64, count int64) float64 {
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
