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
//   - hit/no_hit split inspected traces by whether the trace recorded at least
//     one detection finding; a finding is a rule match, not a proven incident;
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
	TTFTMS      int64          `json:"ttft_ms"`
	TTFTSamples int64          `json:"ttft_samples"`
	Latency     LatencyHealth  `json:"latency"`
	Coverage    Coverage       `json:"coverage"`
	Pipeline    PipelineHealth `json:"pipeline"`
	// Heartbeat is deployment-level (not narrowed by usage dimensions) and is
	// nil when no gateway instance has ever reported.
	Heartbeat *HeartbeatSummary `json:"heartbeat,omitempty"`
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
	Hit          int64 `json:"hit"`
	NoHit        int64 `json:"no_hit"`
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
	return p.HealthFiltered(ctx, from, UsageFilter{})
}

// HealthFiltered is Health narrowed to the optional app/model dimension. The
// same filter applies to the trace counters and to the gateway_audit coverage
// counters (whose app/model live in the payload JSON).
func (p *Traces) HealthFiltered(ctx context.Context, from time.Time, f UsageFilter) (Health, error) {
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
       COALESCE(avg(t.ttft_ms) FILTER (WHERE t.ttft_ms > 0), 0)::bigint,
       count(*) FILTER (WHERE t.ttft_ms > 0),
       count(*) FILTER (WHERE status = 'blocked'),
       count(*) FILTER (WHERE status ~ '^5[0-9][0-9]$'),
       count(*) FILTER (WHERE spans.inspect_spans > 0),
       count(*) FILTER (WHERE jsonb_typeof(t.findings) = 'array' AND jsonb_array_length(t.findings) > 0),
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
WHERE t.organization_id = $1 AND t.started_at >= $2
  AND ($3 = '' OR t.app_id = $3)
  AND ($4 = '' OR t.model = $4)
  AND ($5 = '' OR t.key_id = $5)
  AND ($6 = '' OR t.provider = $6)`, orgID, from, f.AppID, f.Model, f.KeyID, f.Provider).
		Scan(&h.Requests, &h.SuccessRate, &h.P50MS, &h.P95MS, &h.P99MS,
			&h.TTFTMS, &h.TTFTSamples,
			&h.Pipeline.Blocked, &h.Pipeline.Errors, &h.Coverage.Inspected,
			&h.Coverage.Hit,
			&inspectMS, &inspectCount, &upstreamMS, &upstreamCount, &streamMS, &streamCount)
	if err != nil {
		return Health{}, err
	}
	h.SuccessRate = round4(h.SuccessRate)
	h.Coverage.Unchecked = h.Requests - h.Coverage.Inspected
	if h.Coverage.Unchecked < 0 {
		h.Coverage.Unchecked = 0
	}
	h.Coverage.NoHit = h.Coverage.Inspected - h.Coverage.Hit
	if h.Coverage.NoHit < 0 {
		h.Coverage.NoHit = 0
	}

	h.Latency.InspectAvgMS = round1(avgOrZero(inspectMS, inspectCount))
	h.Latency.UpstreamAvgMS = round1(avgOrZero(upstreamMS, upstreamCount))
	h.Latency.StreamAvgMS = round1(avgOrZero(streamMS, streamCount))

	err = p.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE payload->>'action' = 'parse_failed'),
       count(*) FILTER (WHERE payload->>'action' = 'skipped_large_body')
FROM gateway_audit WHERE organization_id = $1 AND occurred_at >= $2
  AND ($3 = '' OR payload->>'app_id' = $3)
  AND ($4 = '' OR payload->>'model' = $4)
  AND ($5 = '' OR payload->>'key_id' = $5)
  AND ($6 = '' OR payload->>'provider' = $6)`, orgID, from, f.AppID, f.Model, f.KeyID, f.Provider).
		Scan(&h.Coverage.ParseFailed, &h.Coverage.SkippedLarge)
	if err != nil {
		return Health{}, err
	}
	hb, err := p.HeartbeatSummary(ctx)
	if err != nil {
		return Health{}, err
	}
	if hb.LastReportedAt != nil {
		h.Heartbeat = &hb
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

// round4 keeps enough precision for the console to render a percentage with
// two decimals (5/6 -> 0.8333 -> 83.33%). Rounding to one decimal used to turn
// it into 0.8 and display 80.00%.
func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
