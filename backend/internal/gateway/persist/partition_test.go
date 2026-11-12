package persist

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// newPartitionTestPool replaces the flat gateway_traces table created by
// newTestPool with the daily-partitioned shape from migration 00046 (plus the
// 00082 organization column and 00053 findings column) and installs the
// migration's partition function inside the test schema.
func newPartitionTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := newTestPool(t)
	ctx := context.Background()
	ddl := []string{
		`DROP TABLE IF EXISTS gwtest.gateway_traces`,
		`DROP TABLE IF EXISTS gwtest.gateway_traces_default`,
		`CREATE TABLE gwtest.gateway_traces (
				organization_id uuid NOT NULL,
				id text NOT NULL, session_id text NOT NULL DEFAULT '', app_id text NOT NULL DEFAULT '',
				model text NOT NULL DEFAULT '', status text NOT NULL DEFAULT '',
				started_at timestamptz NOT NULL, latency_ms integer NOT NULL DEFAULT 0,
				ttft_ms integer NOT NULL DEFAULT 0, input_tokens integer NOT NULL DEFAULT 0,
				output_tokens integer NOT NULL DEFAULT 0, spans jsonb NOT NULL DEFAULT '[]',
				findings jsonb NOT NULL DEFAULT '[]',
				PRIMARY KEY (id, started_at)) PARTITION BY RANGE (started_at)`,
		`CREATE TABLE gwtest.gateway_traces_default PARTITION OF gwtest.gateway_traces DEFAULT`,
		`CREATE OR REPLACE FUNCTION gwtest.gateway_create_trace_partition(day date) RETURNS void AS $$
		BEGIN
			EXECUTE format('CREATE TABLE IF NOT EXISTS gateway_traces_%s PARTITION OF gateway_traces FOR VALUES FROM (%L) TO (%L)',
				to_char(day, 'YYYYMMDD'), day, day + 1);
		END;
		$$ LANGUAGE plpgsql`,
	}
	for _, stmt := range ddl {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("准备分区测试表: %v", err)
		}
	}
	return pool
}

func partitionNames(t *testing.T, pool *pgxpool.Pool) map[string]bool {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
SELECT c.relname FROM pg_inherits i
JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class p ON p.oid = i.inhparent
WHERE p.oid = to_regclass('gateway_traces')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEnsurePartitionsIdempotentAndRoutesDays creates today and tomorrow twice
// (idempotent), then proves rows land in the matching daily partition.
func TestEnsurePartitionsIdempotentAndRoutesDays(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	today := time.Now().UTC().Truncate(24 * time.Hour)

	for i := 0; i < 2; i++ {
		if err := store.EnsurePartitions(ctx, today, 1); err != nil {
			t.Fatalf("EnsurePartitions run %d: %v", i+1, err)
		}
	}
	names := partitionNames(t, pool)
	wantToday := "gateway_traces_" + today.Format("20060102")
	wantTomorrow := "gateway_traces_" + today.AddDate(0, 0, 1).Format("20060102")
	if !names[wantToday] || !names[wantTomorrow] {
		t.Fatalf("partitions = %v, want %s and %s", names, wantToday, wantTomorrow)
	}
	if len(names) != 3 { // two daily partitions + default
		t.Fatalf("partitions = %v, want exactly two daily partitions plus default", names)
	}

	for _, row := range []trace.Trace{
		{ID: "today", StartedAt: today.Add(12 * time.Hour)},
		{ID: "tomorrow", StartedAt: today.AddDate(0, 0, 1).Add(12 * time.Hour)},
	} {
		if err := store.Write(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"today": wantToday, "tomorrow": wantTomorrow} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT tableoid::regclass::text FROM gateway_traces WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("row %s landed in %s, want %s", id, got, want)
		}
	}
}

// TestDropExpiredPartitionsKeepsRetainedDays proves DROP removes only expired
// date-named partitions and leaves retained days, the default partition and
// non-date child tables untouched.
func TestDropExpiredPartitionsKeepsRetainedDays(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	oldDay := today.AddDate(0, 0, -30)
	recentDay := today.AddDate(0, 0, -3)

	if err := store.EnsurePartitions(ctx, oldDay, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsurePartitions(ctx, recentDay, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsurePartitions(ctx, today, 0); err != nil {
		t.Fatal(err)
	}
	// A child table whose name does not carry a strict date suffix must never
	// be dropped by the retention job, even though its range is old.
	if _, err := pool.Exec(ctx, `CREATE TABLE gwtest.gateway_traces_manual PARTITION OF gwtest.gateway_traces FOR VALUES FROM ('2020-01-01') TO ('2020-01-02')`); err != nil {
		t.Fatal(err)
	}

	for _, row := range []trace.Trace{
		{ID: "old", StartedAt: oldDay.Add(12 * time.Hour)},
		{ID: "recent", StartedAt: recentDay.Add(12 * time.Hour)},
		{ID: "today", StartedAt: today.Add(12 * time.Hour)},
		{ID: "default", StartedAt: time.Date(2020, 1, 3, 12, 0, 0, 0, time.UTC)},
	} {
		if err := store.Write(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	dropped, err := store.DropExpiredPartitions(ctx, today.AddDate(0, 0, -7))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"gateway_traces_" + oldDay.Format("20060102")}
	if len(dropped) != 1 || dropped[0] != want[0] {
		t.Fatalf("dropped = %v, want %v", dropped, want)
	}
	names := partitionNames(t, pool)
	for _, kept := range []string{
		"gateway_traces_" + recentDay.Format("20060102"),
		"gateway_traces_" + today.Format("20060102"),
		"gateway_traces_manual",
		"gateway_traces_default",
	} {
		if !names[kept] {
			t.Fatalf("%s was dropped; partitions = %v", kept, names)
		}
	}

	page, err := store.Query(ctx, trace.Query{From: time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC), To: today.AddDate(0, 0, 1), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, item := range page.Items {
		got[item.ID] = true
	}
	if got["old"] {
		t.Fatal("expired partition rows still readable")
	}
	for _, id := range []string{"recent", "today", "default"} {
		if !got[id] {
			t.Fatalf("retained row %s missing: %v", id, got)
		}
	}
}

// TestEnsurePartitionsRefusesDefaultRows proves a day whose rows already sit
// in the default partition is reported, not silently "created"; the other
// requested days are still prepared.
func TestEnsurePartitionsRefusesDefaultRows(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	conflict := today.AddDate(0, 0, 2)

	if err := store.Write(ctx, trace.Trace{ID: "stray", StartedAt: conflict.Add(12 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	err := store.EnsurePartitions(ctx, today, 2)
	if !errors.Is(err, ErrDefaultPartitionRows) {
		t.Fatalf("EnsurePartitions = %v, want ErrDefaultPartitionRows", err)
	}
	names := partitionNames(t, pool)
	if names["gateway_traces_"+conflict.Format("20060102")] {
		t.Fatalf("partition for the conflicting day was created: %v", names)
	}
	for i := 0; i < 2; i++ {
		day := today.AddDate(0, 0, i)
		if !names["gateway_traces_"+day.Format("20060102")] {
			t.Fatalf("non-conflicting day %s missing: %v", day.Format("2006-01-02"), names)
		}
	}
	var tableoid string
	if err := pool.QueryRow(ctx, `SELECT tableoid::regclass::text FROM gateway_traces WHERE id = 'stray'`).Scan(&tableoid); err != nil {
		t.Fatal(err)
	}
	if tableoid != "gateway_traces_default" {
		t.Fatalf("stray row moved to %s; default rows must be migrated explicitly", tableoid)
	}
}

// TestTracePartitionNameStrict proves only the exact daily name shape is
// eligible for DROP; SQL-ish or partial names are rejected.
func TestTracePartitionNameStrict(t *testing.T) {
	good := []string{"gateway_traces_20260101", "gateway_traces_20991231"}
	bad := []string{
		"gateway_traces_2026011",
		"gateway_traces_202601011",
		"gateway_traces_20260101; DROP TABLE x",
		"gateway_traces_default",
		"gateway_traces_2026-01-01",
		"other_traces_20260101",
	}
	for _, name := range good {
		if tracePartitionName.FindStringSubmatch(name) == nil {
			t.Fatalf("%q should be accepted", name)
		}
	}
	for _, name := range bad {
		if tracePartitionName.FindStringSubmatch(name) != nil {
			t.Fatalf("%q should be rejected", name)
		}
	}
}
