package persist

import (
	"context"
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
		// Leftover staging tables from an interrupted backfill must not leak
		// between tests; a fresh test never resumes another test's day.
		`DO $$
		DECLARE r record;
		BEGIN
			FOR r IN
				SELECT c.relname FROM pg_class c
				JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = 'gwtest' AND c.relkind = 'r'
				  AND c.relname LIKE 'gateway_traces_backfill_%'
			LOOP
				EXECUTE format('DROP TABLE IF EXISTS gwtest.%I', r.relname);
			END LOOP;
		END $$`,
		`DROP TABLE IF EXISTS gwtest.gateway_traces`,
		`DROP TABLE IF EXISTS gwtest.gateway_traces_default`,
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

// seedDefaultDay inserts n rows for one UTC day directly into the default
// partition, alternating organizations so cross-tenant migration is exercised.
func seedDefaultDay(t *testing.T, pool *pgxpool.Pool, day time.Time, n int, prefix string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
INSERT INTO gwtest.gateway_traces_default (organization_id, id, started_at)
SELECT CASE WHEN g % 2 = 0 THEN $1::uuid ELSE $2::uuid END,
       $3 || g::text,
       $4::timestamptz + (g % 86400) * interval '1 second'
FROM generate_series(1, $5) AS g`, testOrg, testOrgB, prefix, day, n)
	if err != nil {
		t.Fatalf("预置默认分区数据: %v", err)
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("统计行数: %v", err)
	}
	return n
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(context.Background(), `
SELECT EXISTS (
    SELECT 1 FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'gwtest' AND c.relname = $1)`, name).Scan(&exists); err != nil {
		t.Fatalf("检查表存在: %v", err)
	}
	return exists
}

func countDefaultDay(t *testing.T, pool *pgxpool.Pool, day time.Time) int64 {
	t.Helper()
	return countRows(t, pool, `
SELECT count(*) FROM gwtest.gateway_traces_default
WHERE started_at >= $1 AND started_at < $1 + interval '1 day'`, day)
}

// TestBackfillDefaultPartitionMovesAllBatches moves more than one 2000-row
// batch of a day out of the default partition and proves: the target partition
// receives every row, the default partition is drained only for that day, the
// total row count is unchanged, no row is duplicated and organization_id is
// preserved across tenants.
func TestBackfillDefaultPartitionMovesAllBatches(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	base := time.Now().UTC().Truncate(24 * time.Hour)
	day := base.AddDate(0, 0, -1)
	otherDay := base.AddDate(0, 0, -2)
	const total = 4321 // crosses the 2000-row batch boundary twice
	seedDefaultDay(t, pool, day, total, "move-")
	seedDefaultDay(t, pool, otherDay, 7, "other-")
	before := countRows(t, pool, `SELECT count(*) FROM gwtest.gateway_traces`)

	res, err := store.BackfillDefaultPartition(ctx, day)
	if err != nil {
		t.Fatalf("BackfillDefaultPartition: %v", err)
	}
	if !res.Complete || res.Moved != total || res.Remaining != 0 {
		t.Fatalf("result = %+v, want Complete with %d moved and 0 remaining", res, total)
	}
	target := "gateway_traces_" + day.Format("20060102")
	if !partitionNames(t, pool)[target] {
		t.Fatalf("%s was not created: %v", target, partitionNames(t, pool))
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+target); got != total {
		t.Fatalf("target rows = %d, want %d", got, total)
	}
	if got := countDefaultDay(t, pool, day); got != 0 {
		t.Fatalf("default rows for %s = %d, want 0", day.Format("2006-01-02"), got)
	}
	if got := countDefaultDay(t, pool, otherDay); got != 7 {
		t.Fatalf("default rows for the other day = %d, want 7 untouched", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.gateway_traces`); got != before {
		t.Fatalf("total rows = %d, want %d unchanged", got, before)
	}
	if got := countRows(t, pool, `
SELECT count(*) FROM (
    SELECT id, started_at FROM gwtest.gateway_traces GROUP BY 1, 2 HAVING count(*) > 1) d`); got != 0 {
		t.Fatalf("duplicate (id, started_at) groups = %d, want 0", got)
	}
	var orgA, orgB int64
	if err := pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE organization_id = $1::uuid),
       count(*) FILTER (WHERE organization_id = $2::uuid)
FROM gwtest.`+target, testOrg, testOrgB).Scan(&orgA, &orgB); err != nil {
		t.Fatal(err)
	}
	if orgA != 2160 || orgB != 2161 {
		t.Fatalf("organization counts = %d/%d, want 2160/2161 preserved", orgA, orgB)
	}
	if tableExists(t, pool, "gateway_traces_backfill_"+day.Format("20060102")) {
		t.Fatal("staging table was not dropped after a complete backfill")
	}
}

// TestBackfillDefaultPartitionIsIdempotent proves a repeated call neither
// re-inserts rows nor fails once the partition exists.
func TestBackfillDefaultPartitionIsIdempotent(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3)
	seedDefaultDay(t, pool, day, 10, "idem-")

	first, err := store.BackfillDefaultPartition(ctx, day)
	if err != nil || !first.Complete || first.Moved != 10 {
		t.Fatalf("first call = %+v, %v; want complete with 10 moved", first, err)
	}
	second, err := store.BackfillDefaultPartition(ctx, day)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if !second.Complete || second.Moved != 0 || second.Remaining != 0 {
		t.Fatalf("second call = %+v, want complete with nothing moved", second)
	}
	target := "gateway_traces_" + day.Format("20060102")
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+target); got != 10 {
		t.Fatalf("target rows after repeat = %d, want 10 (no duplicates)", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.gateway_traces`); got != 10 {
		t.Fatalf("total rows after repeat = %d, want 10", got)
	}
}

// TestBackfillDefaultPartitionResumesWithinBudget proves the per-run batch
// budget is respected, progress is reported, and the next call resumes from
// the staged rows without losing or duplicating any.
func TestBackfillDefaultPartitionResumesWithinBudget(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	oldBatch, oldMax := backfillBatchSize, backfillMaxBatches
	backfillBatchSize, backfillMaxBatches = 2, 1
	t.Cleanup(func() { backfillBatchSize, backfillMaxBatches = oldBatch, oldMax })

	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -4)
	seedDefaultDay(t, pool, day, 6, "budget-")
	staging := "gateway_traces_backfill_" + day.Format("20060102")
	target := "gateway_traces_" + day.Format("20060102")

	res, err := store.BackfillDefaultPartition(ctx, day)
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if res.Complete || res.Moved != 2 || res.Remaining != 4 {
		t.Fatalf("first call = %+v, want incomplete with 2 moved and 4 remaining", res)
	}
	if partitionNames(t, pool)[target] {
		t.Fatal("partition was created before the default partition was drained")
	}
	if got := countDefaultDay(t, pool, day); got != 4 {
		t.Fatalf("default rows after first call = %d, want 4", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+staging); got != 2 {
		t.Fatalf("staged rows after first call = %d, want 2", got)
	}

	backfillBatchSize, backfillMaxBatches = oldBatch, oldMax
	res, err = store.BackfillDefaultPartition(ctx, day)
	if err != nil {
		t.Fatalf("resumed call: %v", err)
	}
	if !res.Complete || res.Moved != 4 {
		t.Fatalf("resumed call = %+v, want complete with 4 more moved", res)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+target); got != 6 {
		t.Fatalf("target rows = %d, want 6", got)
	}
	if got := countDefaultDay(t, pool, day); got != 0 {
		t.Fatalf("default rows = %d, want 0", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.gateway_traces`); got != 6 {
		t.Fatalf("total rows = %d, want 6", got)
	}
	if tableExists(t, pool, staging) {
		t.Fatal("staging table survived a complete backfill")
	}
}

// TestBackfillDefaultPartitionRefusesUnattachedTarget proves a pre-existing
// relation that is not a partition of gateway_traces is reported instead of
// overwritten, and that no default row is moved.
func TestBackfillDefaultPartitionRefusesUnattachedTarget(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	seedDefaultDay(t, pool, day, 3, "conflict-")
	target := "gateway_traces_" + day.Format("20060102")
	t.Cleanup(func() {
		// The deliberately broken table is not a partition, so the shared test
		// reset cannot drop it; remove it explicitly.
		_, _ = pool.Exec(context.Background(), `DROP TABLE IF EXISTS gwtest.`+target)
	})
	if _, err := pool.Exec(ctx, `CREATE TABLE gwtest.`+target+` (LIKE gwtest.gateway_traces INCLUDING DEFAULTS)`); err != nil {
		t.Fatal(err)
	}

	if _, err := store.BackfillDefaultPartition(ctx, day); err == nil {
		t.Fatal("BackfillDefaultPartition accepted an unattached target table")
	}
	if got := countDefaultDay(t, pool, day); got != 3 {
		t.Fatalf("default rows = %d, want 3 untouched", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.gateway_traces`); got != 3 {
		t.Fatalf("partitioned table rows = %d, want 3", got)
	}
	attached := false
	if err := pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhrelid = to_regclass($1))`, target).Scan(&attached); err != nil {
		t.Fatal(err)
	}
	if attached {
		t.Fatal("unattached target was attached by the backfill")
	}
}

// TestBackfillDefaultPartitionFailureKeepsRows injects an error into the
// partition creation step and proves rows are never lost: they stay either in
// the default partition or in the staging table, and a later retry completes.
func TestBackfillDefaultPartitionFailureKeepsRows(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -6)
	seedDefaultDay(t, pool, day, 3, "fail-")
	staging := "gateway_traces_backfill_" + day.Format("20060102")
	target := "gateway_traces_" + day.Format("20060102")

	original := `CREATE OR REPLACE FUNCTION gwtest.gateway_create_trace_partition(day date) RETURNS void AS $$
	BEGIN
		EXECUTE format('CREATE TABLE IF NOT EXISTS gateway_traces_%s PARTITION OF gateway_traces FOR VALUES FROM (%L) TO (%L)',
			to_char(day, 'YYYYMMDD'), day, day + 1);
	END;
	$$ LANGUAGE plpgsql`
	if _, err := pool.Exec(ctx, `CREATE OR REPLACE FUNCTION gwtest.gateway_create_trace_partition(day date) RETURNS void AS $$
	BEGIN
		RAISE EXCEPTION 'injected partition failure';
	END;
	$$ LANGUAGE plpgsql`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), original); err != nil {
			t.Logf("恢复分区函数失败: %v", err)
		}
	})

	if _, err := store.BackfillDefaultPartition(ctx, day); err == nil {
		t.Fatal("BackfillDefaultPartition succeeded despite the injected failure")
	}
	staged := int64(0)
	if tableExists(t, pool, staging) {
		staged = countRows(t, pool, `SELECT count(*) FROM gwtest.`+staging)
	}
	if lost := countDefaultDay(t, pool, day) + staged; lost != 3 {
		t.Fatalf("default+staging rows = %d, want 3 (no row may be lost)", lost)
	}
	if partitionNames(t, pool)[target] {
		t.Fatal("partition was created even though creation failed")
	}

	if _, err := pool.Exec(ctx, original); err != nil {
		t.Fatal(err)
	}
	res, err := store.BackfillDefaultPartition(ctx, day)
	if err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
	if !res.Complete {
		t.Fatalf("retry = %+v, want complete", res)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+target); got != 3 {
		t.Fatalf("target rows after retry = %d, want 3", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.gateway_traces`); got != 3 {
		t.Fatalf("total rows after retry = %d, want 3", got)
	}
	if tableExists(t, pool, staging) {
		t.Fatal("staging table survived the retry")
	}
}

// TestEnsurePartitionsBackfillsDefaultDay proves the scheduler path drains a
// day that already has default rows and then creates the partition instead of
// only reporting an error.
func TestEnsurePartitionsBackfillsDefaultDay(t *testing.T) {
	pool := newPartitionTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	conflict := today.AddDate(0, 0, 2)
	seedDefaultDay(t, pool, conflict, 5, "auto-")

	if err := store.EnsurePartitions(ctx, today, 2); err != nil {
		t.Fatalf("EnsurePartitions: %v", err)
	}
	names := partitionNames(t, pool)
	target := "gateway_traces_" + conflict.Format("20060102")
	if !names[target] {
		t.Fatalf("partition %s missing: %v", target, names)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+target); got != 5 {
		t.Fatalf("target rows = %d, want 5", got)
	}
	if got := countDefaultDay(t, pool, conflict); got != 0 {
		t.Fatalf("default rows = %d, want 0", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM gwtest.`+target+` WHERE organization_id = $1::uuid`, testOrg); got != 2 {
		t.Fatalf("test org rows = %d, want 2 preserved", got)
	}
	for i := 0; i < 2; i++ {
		day := today.AddDate(0, 0, i)
		if !names["gateway_traces_"+day.Format("20060102")] {
			t.Fatalf("non-conflicting day %s missing: %v", day.Format("2006-01-02"), names)
		}
	}
}

// TestBackfillDefaultPartitionRejectsInvalidDay proves the date parameter is
// validated before any SQL touches the database.
func TestBackfillDefaultPartitionRejectsInvalidDay(t *testing.T) {
	store := NewTraces(newPartitionTestPool(t))
	bad := []time.Time{
		{},
		time.Date(1999, 12, 31, 0, 0, 0, 0, time.UTC),
		time.Date(2101, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	for _, day := range bad {
		if _, err := store.BackfillDefaultPartition(context.Background(), day); err == nil {
			t.Fatalf("BackfillDefaultPartition(%v) = nil error, want validation failure", day)
		}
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
