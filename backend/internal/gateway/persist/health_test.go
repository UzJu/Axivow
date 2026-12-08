package persist

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func TestHealthAggregatesDerivedMetrics(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	rows := []trace.Trace{
		{ID: "t1", Status: "200", StartedAt: now.Add(-3 * time.Minute), LatencyMS: 10, TTFTMS: 100,
			Spans:    []trace.Span{{Name: "inspect", DurationMS: 4}, {Name: "upstream", DurationMS: 10}},
			Findings: []trace.Finding{{RuleID: "r1", Action: "alert"}}},
		{ID: "t2", Status: "201", StartedAt: now.Add(-2 * time.Minute), LatencyMS: 20,
			Spans: []trace.Span{{Name: "inspect", DurationMS: 6}}},
		{ID: "t3", Status: "500", StartedAt: now.Add(-time.Minute), LatencyMS: 30, TTFTMS: 300},
		{ID: "t4", Status: "blocked", StartedAt: now, LatencyMS: 40, Spans: []trace.Span{}},
	}
	for _, row := range rows {
		if err := store.Write(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	audit := []struct {
		id     string
		action string
	}{
		{"a1", "parse_failed"},
		{"a2", "skipped_large_body"},
		{"a3", "inspect_ok"},
	}
	for _, ev := range audit {
		if _, err := pool.Exec(ctx, `INSERT INTO gateway_audit (event_id, organization_id, occurred_at, decision, payload)
VALUES ($1, $2, $3, 'allow', jsonb_build_object('action', $4::text))`, ev.id, testOrg, now.Add(-time.Minute), ev.action); err != nil {
			t.Fatal(err)
		}
	}

	h, err := store.Health(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if h.Requests != 4 {
		t.Fatalf("requests = %d", h.Requests)
	}
	if h.SuccessRate != 0.5 {
		t.Fatalf("success_rate = %v", h.SuccessRate)
	}
	if h.P50MS != 25 {
		t.Fatalf("p50 = %d, want 25", h.P50MS)
	}
	if h.P95MS < h.P50MS || h.P95MS > 40 {
		t.Fatalf("p95 = %d out of range", h.P95MS)
	}
	if h.P99MS < h.P95MS || h.P99MS > 40 {
		t.Fatalf("p99 = %d out of range", h.P99MS)
	}
	if h.Latency.InspectAvgMS != 5 {
		t.Fatalf("inspect_avg_ms = %v, want 5", h.Latency.InspectAvgMS)
	}
	if h.Latency.UpstreamAvgMS != 10 {
		t.Fatalf("upstream_avg_ms = %v, want 10", h.Latency.UpstreamAvgMS)
	}
	if h.Latency.StreamAvgMS != 0 {
		t.Fatalf("stream_avg_ms = %v, want 0", h.Latency.StreamAvgMS)
	}
	if h.Coverage.Inspected != 2 || h.Coverage.Unchecked != 2 {
		t.Fatalf("coverage = %+v", h.Coverage)
	}
	if h.Coverage.Hit != 1 || h.Coverage.NoHit != 1 {
		t.Fatalf("coverage hit split = %+v", h.Coverage)
	}
	if h.TTFTSamples != 2 || h.TTFTMS != 200 {
		t.Fatalf("ttft = %d / %d samples, want 200 / 2", h.TTFTMS, h.TTFTSamples)
	}
	if h.Coverage.ParseFailed != 1 || h.Coverage.SkippedLarge != 1 {
		t.Fatalf("coverage audit = %+v", h.Coverage)
	}
	if h.Pipeline.Blocked != 1 || h.Pipeline.Errors != 1 {
		t.Fatalf("pipeline = %+v", h.Pipeline)
	}
}

func TestHealthEmptyWindow(t *testing.T) {
	pool := newTestPool(t)
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	h, err := store.Health(context.Background(), time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if h.Requests != 0 || h.SuccessRate != 0 || h.Coverage.Unchecked != 0 {
		t.Fatalf("empty health = %+v", h)
	}
}
