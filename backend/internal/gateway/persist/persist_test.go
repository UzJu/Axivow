package persist

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

const testDSN = "postgres://axivow:axivow_local_dev@127.0.0.1:5432/axivow_test?sslmode=disable"

// Two valid organization UUIDs; the test schema uses the same uuid column type
// as production so string->uuid encoding is exercised too.
const (
	testOrg  = "11111111-1111-1111-1111-111111111111"
	testOrgB = "22222222-2222-2222-2222-222222222222"
)

// newTestPool isolates gateway tables in the gwtest schema so persist tests do
// not collide with storage tests sharing axivow_test.
func newTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(testDSN)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO gwtest")
		return err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	ddl := []string{
		`CREATE SCHEMA IF NOT EXISTS gwtest`,
		`DROP TABLE IF EXISTS gwtest.gateway_traces`,
		`CREATE TABLE gwtest.gateway_traces (
				organization_id uuid NOT NULL,
				id text NOT NULL, session_id text NOT NULL DEFAULT '', app_id text NOT NULL DEFAULT '',
				key_id text NOT NULL DEFAULT '', provider text NOT NULL DEFAULT '',
				route_id text NOT NULL DEFAULT '',
				model text NOT NULL DEFAULT '', status text NOT NULL DEFAULT '',
				started_at timestamptz NOT NULL, latency_ms integer NOT NULL DEFAULT 0,
				ttft_ms integer NOT NULL DEFAULT 0, input_tokens integer NOT NULL DEFAULT 0,
				output_tokens integer NOT NULL DEFAULT 0, spans jsonb NOT NULL DEFAULT '[]',
				findings jsonb NOT NULL DEFAULT '[]',
				PRIMARY KEY (id, started_at))`,
		`DROP TABLE IF EXISTS gwtest.gateway_heartbeats`,
		`CREATE TABLE gwtest.gateway_heartbeats (
				organization_id uuid NOT NULL, instance_id text NOT NULL,
				version text NOT NULL DEFAULT '', started_at timestamptz NOT NULL,
				reported_at timestamptz NOT NULL,
				PRIMARY KEY (organization_id, instance_id))`,
		`DROP TABLE IF EXISTS gwtest.gateway_request_logs`,
		`CREATE TABLE gwtest.gateway_request_logs (
				organization_id uuid NOT NULL, request_id text PRIMARY KEY,
				captured_at timestamptz NOT NULL DEFAULT now(), content bytea NOT NULL)`,
		`DROP TABLE IF EXISTS gwtest.gateway_trace_content`,
		`CREATE TABLE gwtest.gateway_trace_content (
				organization_id uuid NOT NULL, trace_id text NOT NULL, created_at timestamptz NOT NULL,
				content bytea NOT NULL,
				PRIMARY KEY (trace_id, created_at))`,
		`DROP TABLE IF EXISTS gwtest.gateway_audit`,
		`CREATE TABLE gwtest.gateway_audit (
				event_id text PRIMARY KEY, organization_id uuid NOT NULL,
				occurred_at timestamptz NOT NULL DEFAULT now(),
				decision text NOT NULL, payload jsonb NOT NULL)`,
		`DROP TABLE IF EXISTS gwtest.runtime_events`,
		`CREATE TABLE gwtest.runtime_events (
				organization_id uuid NOT NULL, installation_id text NOT NULL, endpoint_id text,
				event_id text NOT NULL, sequence bigint NOT NULL DEFAULT 0, agent_product text NOT NULL,
				surface text NOT NULL, native_event_name text NOT NULL, normalized_fields jsonb NOT NULL,
				observed_at timestamptz NOT NULL, source text NOT NULL,
				UNIQUE (organization_id, source, installation_id, event_id))`,
	}
	for _, stmt := range ddl {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			pool.Close()
			t.Fatalf("准备测试表: %v", err)
		}
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestTracesWriteQueryAndAggregates(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	rows := []trace.Trace{
		{ID: "t1", AppID: "app-a", Model: "gpt", Status: "200", StartedAt: now.Add(-2 * time.Hour), LatencyMS: 100, TTFTMS: 40, InputTokens: 10, OutputTokens: 5, Spans: []trace.Span{{Name: "upstream", DurationMS: 90, Status: "ok"}}},
		{ID: "t2", AppID: "app-b", Model: "claude", Status: "blocked", StartedAt: now.Add(-time.Hour), LatencyMS: 20, InputTokens: 2},
		{ID: "t3", AppID: "app-a", Model: "gpt", Status: "200", StartedAt: now, LatencyMS: 200, TTFTMS: 60, InputTokens: 7, OutputTokens: 3},
	}
	for _, row := range rows {
		if err := store.Write(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Query(ctx, trace.Query{From: now.Add(-3 * time.Hour), To: now.Add(time.Minute), Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].ID != "t3" || got.Items[1].ID != "t2" {
		t.Fatalf("newest-first limit failed: %+v", got)
	}
	if !got.HasMore || got.NextCursor == "" {
		t.Fatalf("first page should carry a cursor: %+v", got)
	}
	next, err := store.Query(ctx, trace.Query{From: now.Add(-3 * time.Hour), To: now.Add(time.Minute), Limit: 2, Cursor: got.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Items) != 1 || next.Items[0].ID != "t1" || next.HasMore {
		t.Fatalf("cursor page = %+v", next)
	}

	filtered, err := store.Query(ctx, trace.Query{From: now.Add(-3 * time.Hour), To: now.Add(time.Minute), AppID: "app-a", Limit: 10})
	if err != nil || len(filtered.Items) != 2 {
		t.Fatalf("app filter: %v %+v", err, filtered)
	}

	offset, err := store.Query(ctx, trace.Query{From: now.Add(-3 * time.Hour), To: now.Add(time.Minute), Limit: 10, Offset: 1})
	if err != nil || len(offset.Items) != 2 || offset.Items[0].ID != "t2" {
		t.Fatalf("offset: %v %+v", err, offset)
	}

	series, err := store.Series(ctx, now.Add(-3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var total, blocked int64
	for _, p := range series {
		total += p.Requests
		blocked += p.Blocked
	}
	if total != 3 || blocked != 1 {
		t.Fatalf("series totals = %d blocked=%d (%+v)", total, blocked, series)
	}

	models, err := store.Models(ctx, now.Add(-3*time.Hour))
	if err != nil || len(models) != 2 {
		t.Fatalf("models: %v %+v", err, models)
	}
	if models[0].Model != "gpt" || models[0].Tokens != 25 {
		t.Fatalf("model aggregation = %+v", models)
	}
}

func TestEventsWriteRuntimeIdempotent(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewEvents(pool)
	store.SetOrganizationID(testOrg)
	ev := events.Event{
		TraceID: "t1", Direction: "request", AppID: "app", Model: "gpt",
		Categories: []string{"pii.phone"}, Decision: "redact", ObservedAt: time.Now().UTC(),
	}
	if err := store.WriteRuntime(ctx, testOrg, ev); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRuntime(ctx, testOrg, ev); err != nil {
		t.Fatalf("duplicate must be ignored, got %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM runtime_events WHERE source = 'gateway' AND organization_id = $1`, testOrg).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("event count = %d", count)
	}
	var install string
	_ = pool.QueryRow(ctx, `SELECT installation_id FROM runtime_events LIMIT 1`).Scan(&install)
	if install != "gateway:"+testOrg {
		t.Fatalf("installation_id = %q", install)
	}
}

func TestTraceContentRoundTrip(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC()
	if _, ok, err := store.GetContent(ctx, "missing"); err != nil || ok {
		t.Fatalf("missing content: ok=%v err=%v", ok, err)
	}
	payload := []byte(`{"request":"hello","response":"world"}`)
	if err := store.PutContent(ctx, "t1", now, payload); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.GetContent(ctx, "t1")
	if err != nil || !ok || string(got) != string(payload) {
		t.Fatalf("content = %s ok=%v err=%v", got, ok, err)
	}
}

func TestRequestLogRoundTrip(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewRequestLogs(pool)
	store.SetOrganizationID(testOrg)
	if _, ok, err := store.Get(ctx, "missing"); err != nil || ok {
		t.Fatalf("missing = %v %v", ok, err)
	}
	if err := store.Put(ctx, "req-1", time.Now().UTC(), []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "req-1", time.Now().UTC(), []byte("sealed-2")); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Get(ctx, "req-1")
	if err != nil || !ok || string(got) != "sealed-2" {
		t.Fatalf("get = %q %v %v", got, ok, err)
	}
}

func TestRequestLogBatchUpsert(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewRequestLogs(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	entries := []RequestLogEntry{
		{RequestID: "batch-1", CapturedAt: now, Sealed: []byte("one")},
		{RequestID: "batch-2", Sealed: []byte("two")},
	}
	if err := store.PutBatch(ctx, entries); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"batch-1": "one", "batch-2": "two"} {
		got, ok, err := store.Get(ctx, id)
		if err != nil || !ok || string(got) != want {
			t.Fatalf("get %s = %q ok=%v err=%v", id, got, ok, err)
		}
	}
	// Re-sending an overlapping batch must upsert in place, not duplicate.
	if err := store.PutBatch(ctx, []RequestLogEntry{
		{RequestID: "batch-1", CapturedAt: now, Sealed: []byte("one-updated")},
	}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Get(ctx, "batch-1")
	if err != nil || !ok || string(got) != "one-updated" {
		t.Fatalf("upsert = %q ok=%v err=%v", got, ok, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_request_logs WHERE request_id LIKE 'batch-%'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("row count = %d", count)
	}
	if err := store.PutBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch = %v", err)
	}
}

func TestTracesWriteBatch(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	batch := []trace.Trace{
		{ID: "b1", AppID: "app-a", Model: "gpt", Status: "200", StartedAt: now, LatencyMS: 10,
			Spans: []trace.Span{{Name: "upstream", DurationMS: 8, Status: "ok"}}},
		{ID: "b2", AppID: "app-b", Model: "claude", Status: "blocked", StartedAt: now.Add(time.Second)},
		{ID: "b3", AppID: "app-a", Model: "gpt", Status: "200", StartedAt: now.Add(2 * time.Second),
			Findings: []trace.Finding{{RuleID: "r1", Detector: "dlp", Action: "redact", Count: 1}}},
	}
	if err := store.WriteBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_traces`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("row count = %d", count)
	}
	// nil spans/findings must be stored as empty arrays, not JSON null.
	var spans, findings []byte
	if err := pool.QueryRow(ctx, `SELECT spans, findings FROM gateway_traces WHERE id = 'b2'`).Scan(&spans, &findings); err != nil {
		t.Fatal(err)
	}
	if string(spans) != "[]" || string(findings) != "[]" {
		t.Fatalf("nil slices stored as %s / %s", spans, findings)
	}
	var model string
	if err := pool.QueryRow(ctx, `SELECT model FROM gateway_traces WHERE id = 'b1'`).Scan(&model); err != nil || model != "gpt" {
		t.Fatalf("b1 model = %q err=%v", model, err)
	}

	// Re-sending the same batch is idempotent.
	if err := store.WriteBatch(ctx, batch); err != nil {
		t.Fatalf("duplicate batch = %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_traces`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("row count after resend = %d", count)
	}
	if err := store.WriteBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch = %v", err)
	}
}

func TestTracesWriteBatchConflictDoesNotDropOthers(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.Write(ctx, trace.Trace{ID: "c1", Model: "original", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteBatch(ctx, []trace.Trace{
		{ID: "c1", Model: "changed", StartedAt: now}, // conflicts with the existing row
		{ID: "c2", Model: "new", StartedAt: now},
	}); err != nil {
		t.Fatalf("conflict inside batch must not fail the batch: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_traces`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("row count = %d", count)
	}
	var model string
	if err := pool.QueryRow(ctx, `SELECT model FROM gateway_traces WHERE id = 'c1'`).Scan(&model); err != nil || model != "original" {
		t.Fatalf("conflicting row must keep its stored value, got %q err=%v", model, err)
	}
	if err := pool.QueryRow(ctx, `SELECT model FROM gateway_traces WHERE id = 'c2'`).Scan(&model); err != nil || model != "new" {
		t.Fatalf("non-conflicting row = %q err=%v", model, err)
	}
}

func TestTraceContentPutBatch(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	entries := []TraceContentEntry{
		{TraceID: "tc1", At: now, Payload: []byte("sealed-one")},
		{TraceID: "tc2", Payload: []byte("sealed-two")}, // zero At defaults to now
	}
	if err := store.PutContentBatch(ctx, entries); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"tc1": "sealed-one", "tc2": "sealed-two"} {
		got, ok, err := store.GetContent(ctx, id)
		if err != nil || !ok || string(got) != want {
			t.Fatalf("get %s = %q ok=%v err=%v", id, got, ok, err)
		}
	}
	// Re-sending an overlapping batch must upsert in place, not duplicate.
	if err := store.PutContentBatch(ctx, []TraceContentEntry{
		{TraceID: "tc1", At: now, Payload: []byte("sealed-one-updated")},
	}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.GetContent(ctx, "tc1")
	if err != nil || !ok || string(got) != "sealed-one-updated" {
		t.Fatalf("upsert = %q ok=%v err=%v", got, ok, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_trace_content`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("row count = %d", count)
	}
	if err := store.PutContentBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch = %v", err)
	}
}
