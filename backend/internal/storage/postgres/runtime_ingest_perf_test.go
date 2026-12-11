package postgres

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// The ingestion performance tests are opt-in: the 100K case is far too slow
// for the normal package test run.
var ingestPerf = flag.Bool("ingest-perf", false, "run PostgreSQL ingestion performance tests")

const (
	perfDatabase = "axivow_ingest_perf"
	perfPassword = "axivow_local_dev"
)

func perfDSN(database string) string {
	return fmt.Sprintf("postgres://axivow:%s@127.0.0.1:5432/%s?sslmode=disable", perfPassword, database)
}

func perfConfig() Config {
	return Config{
		Host:     "127.0.0.1",
		Port:     5432,
		Database: perfDatabase,
		User:     "axivow",
		Password: perfPassword,
		SSLMode:  "disable",
	}
}

// ensurePerfDatabase creates the isolated performance database on demand. It
// never touches the shared axivow_test schema used by the correctness tests.
func ensurePerfDatabase(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("pgx", perfDSN("postgres"))
	if err != nil {
		t.Skipf("跳过：无法连接 PostgreSQL: %v", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 不可用: %v", err)
	}
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, perfDatabase).Scan(&exists); err != nil {
		t.Fatalf("查询性能数据库: %v", err)
	}
	if exists {
		return
	}
	if _, err := db.ExecContext(ctx, `CREATE DATABASE `+perfDatabase); err != nil {
		t.Fatalf("创建性能数据库 %s: %v", perfDatabase, err)
	}
}

var migrationName = regexp.MustCompile(`^(\d+)_.*\.sql$`)

// tempIngestMigrationDir copies the runtime migrations into a temporary directory.
// In-progress gateway migrations (00045+) are excluded so ingestion profiling
// is not blocked by unrelated uncommitted schema work.
func tempIngestMigrationDir(t *testing.T) string {
	t.Helper()
	source := filepath.Join("..", "..", "..", "migrations")
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatalf("读取迁移目录: %v", err)
	}
	dir := t.TempDir()
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := migrationName.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		var version int
		if _, err := fmt.Sscanf(match[1], "%d", &version); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(source, entry.Name()))
		if err != nil {
			t.Fatalf("读取迁移 %s: %v", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o600); err != nil {
			t.Fatalf("写入临时迁移 %s: %v", entry.Name(), err)
		}
	}
	return dir
}

func newPerfStore(t *testing.T) *Store {
	t.Helper()
	ensurePerfDatabase(t)
	ctx := context.Background()
	db, err := sql.Open("pgx", perfDSN(perfDatabase))
	if err != nil {
		t.Fatalf("打开性能库: %v", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("连接性能库: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置性能库 schema: %v", err)
	}
	if err := Migrate(perfConfig(), tempIngestMigrationDir(t)); err != nil {
		t.Fatalf("迁移性能库: %v", err)
	}
	store, err := New(ctx, perfConfig())
	if err != nil {
		t.Fatalf("连接性能库: %v", err)
	}
	store.ConfigureSessionMemory(true, "redacted_excerpt")
	t.Cleanup(store.Close)
	return store
}

func seedPerfOrg(t *testing.T, store *Store) (string, string) {
	t.Helper()
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000aa"
	bootstrapOrg(ctx, t, store, orgID, "org-perf", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-perf", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	return orgID, endpoint.ID
}

func buildPerfEvents(endpointID string, count int, sessionID string) []runtime.Event {
	base := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	names := []string{"UserPromptSubmit", "PreToolUse", "PostToolUse"}
	events := make([]runtime.Event, 0, count)
	for i := 0; i < count; i++ {
		events = append(events, runtime.Event{
			InstallationID:  "inst-perf",
			EndpointID:      endpointID,
			EventID:         fmt.Sprintf("evt-%06d", i),
			Sequence:        int64(i + 1),
			AgentProduct:    "claude-code",
			Surface:         "cli",
			NativeEventName: names[i%len(names)],
			NormalizedJSON:  []byte(`{"tool_name":"Bash","tool_input":{"command":"ls -la"},"prompt":"investigate"}`),
			ObservedAt:      base.Add(time.Duration(i) * time.Second),
			NativeSessionID: sessionID,
			OSUserID:        "501",
			AgentInstanceID: "claude-perf",
			SessionIDSource: "native",
		})
	}
	return events
}

type ingestPhaseTimings struct {
	JudgmentSettings time.Duration
	AssetResolve     time.Duration
	InsertEvents     time.Duration
	Sort             time.Duration
	EnsureSession    time.Duration
	BindSession      time.Duration
	LegacyLifecycle  time.Duration
	Derivations      time.Duration
	MemoryBatch      time.Duration
	Harness          time.Duration
	Commit           time.Duration
	Total            time.Duration
}

func (p ingestPhaseTimings) report(t *testing.T, label string, events int) {
	t.Helper()
	t.Logf("%s events=%d total=%s", label, events, p.Total.Round(time.Millisecond))
	for _, row := range []struct {
		name string
		d    time.Duration
	}{
		{"judgment-settings", p.JudgmentSettings},
		{"asset-resolve", p.AssetResolve},
		{"insert-events", p.InsertEvents},
		{"sort", p.Sort},
		{"ensure-session", p.EnsureSession},
		{"bind-session", p.BindSession},
		{"legacy-lifecycle", p.LegacyLifecycle},
		{"derivations", p.Derivations},
		{"memory-batch", p.MemoryBatch},
		{"harness-projection", p.Harness},
		{"commit", p.Commit},
	} {
		share := float64(0)
		if p.Total > 0 {
			share = float64(row.d) / float64(p.Total) * 100
		}
		t.Logf("  %-18s %10s  %5.1f%%", row.name, row.d.Round(time.Millisecond), share)
	}
}

// profileLegacyIngest reproduces the pre-optimization per-event pipeline with
// phase timers. It exists so the baseline attribution stays reproducible after
// IngestEvents is rewritten; the queries are a frozen copy of that baseline.
func profileLegacyIngest(ctx context.Context, t *testing.T, store *Store, orgID string, events []runtime.Event, judgmentEnabled bool) (int, ingestPhaseTimings) {
	t.Helper()
	var p ingestPhaseTimings
	start := time.Now()
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer tx.Rollback(ctx)

	mark := time.Now()
	enabled, err := judgmentAsyncEnabled(ctx, tx, orgID)
	if err != nil {
		t.Fatalf("judgmentAsyncEnabled: %v", err)
	}
	p.JudgmentSettings += time.Since(mark)
	judgmentEnabled = enabled

	accepted := make([]runtime.Event, 0, len(events))
	for _, e := range events {
		mark = time.Now()
		link := store.resolveEventAssetLink(ctx, tx, orgID, e)
		p.AssetResolve += time.Since(mark)
		e.AssetID = link.AssetID
		e.AssetVersionID = link.AssetVersionID
		e.AssetLinkSource = link.Source

		mark = time.Now()
		tag, err := tx.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence,
   agent_product, product_version, adapter_version, surface, native_event_name,
   native_schema_version, native_agent_id, native_tool_id, session_run_id,
   field_coverage, normalized_fields, native_payload_json, observed_at,
   asset_id, asset_version_id, asset_link_source)
VALUES ($1, $2, $3, NULL, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18,
        $19, $20, $21)
ON CONFLICT (installation_id, event_id) DO NOTHING`,
			orgID, e.InstallationID, e.EndpointID, e.EventID, e.Sequence,
			e.AgentProduct, e.ProductVersion, e.AdapterVersion, e.Surface, e.NativeEventName,
			e.NativeSchemaVersion, e.NativeAgentID, e.NativeToolID, e.SessionRunID,
			e.FieldCoverage, e.NormalizedJSON, e.NativePayload, e.ObservedAt,
			nullableID(link.AssetID), nullableID(link.AssetVersionID), link.Source)
		p.InsertEvents += time.Since(mark)
		if err != nil {
			t.Fatalf("insert event: %v", err)
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		accepted = append(accepted, e)
	}

	mark = time.Now()
	sort.SliceStable(accepted, func(i, j int) bool {
		return eventOrderKey(accepted[i]) < eventOrderKey(accepted[j])
	})
	p.Sort += time.Since(mark)

	harnessSessions := map[string]bool{}
	memoryEventsBySession := map[string][]runtime.Event{}
	for _, e := range accepted {
		if e.NativeSessionID == "" {
			mark = time.Now()
			if err := store.recordDecision(ctx, tx, orgID, nil, e); err != nil {
				t.Fatalf("recordDecision: %v", err)
			}
			p.Derivations += time.Since(mark)
			mark = time.Now()
			if err := store.recordIngestDerivations(ctx, tx, orgID, e, "", judgmentEnabled); err != nil {
				t.Fatalf("derivations: %v", err)
			}
			p.Derivations += time.Since(mark)
			continue
		}
		mark = time.Now()
		sessionID, err := ensureSession(ctx, tx, orgID, e, e.ObservedAt, e.ObservedAt, normalizedCwd(e.NormalizedJSON))
		p.EnsureSession += time.Since(mark)
		if err != nil {
			t.Fatalf("ensureSession: %v", err)
		}
		mark = time.Now()
		if _, err := tx.Exec(ctx, `
UPDATE runtime_events SET session_id = $1
WHERE organization_id = $2 AND installation_id = $3 AND event_id = $4`,
			sessionID, orgID, e.InstallationID, e.EventID); err != nil {
			t.Fatalf("bind session: %v", err)
		}
		p.BindSession += time.Since(mark)
		if e.AgentProduct == harnessProduct {
			harnessSessions[sessionID] = true
		} else {
			mark = time.Now()
			if err := applyLegacyLifecycle(ctx, tx, sessionID, e); err != nil {
				t.Fatalf("lifecycle: %v", err)
			}
			p.LegacyLifecycle += time.Since(mark)
		}
		mark = time.Now()
		if err := store.recordDecision(ctx, tx, orgID, &sessionID, e); err != nil {
			t.Fatalf("recordDecision: %v", err)
		}
		p.Derivations += time.Since(mark)
		mark = time.Now()
		if err := store.recordIngestDerivations(ctx, tx, orgID, e, sessionID, judgmentEnabled); err != nil {
			t.Fatalf("derivations: %v", err)
		}
		p.Derivations += time.Since(mark)
		if store.sessionMemoryEnabled {
			memoryEventsBySession[sessionID] = append(memoryEventsBySession[sessionID], e)
		}
	}

	mark = time.Now()
	for sessionID, sessionEvents := range memoryEventsBySession {
		store.recordSessionMemoryBatch(ctx, tx, orgID, sessionID, sessionEvents, "redacted_excerpt")
	}
	p.MemoryBatch += time.Since(mark)

	mark = time.Now()
	for sessionID := range harnessSessions {
		if err := applyHarnessProjection(ctx, tx, orgID, sessionID); err != nil {
			t.Fatalf("harness projection: %v", err)
		}
	}
	p.Harness += time.Since(mark)

	mark = time.Now()
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	p.Commit += time.Since(mark)
	p.Total = time.Since(start)
	return len(accepted), p
}

// TestIngestPerfPhaseProfile records the per-phase cost of the legacy
// per-event pipeline so optimization decisions are based on measurements.
func TestIngestPerfPhaseProfile(t *testing.T) {
	if !*ingestPerf {
		t.Skip("设置 -ingest-perf 运行性能测试")
	}
	store := newPerfStore(t)
	ctx := context.Background()
	orgID, endpointID := seedPerfOrg(t, store)
	settings := judgmentSettingsForPerf(t, store, orgID, true)
	_ = settings

	events := buildPerfEvents(endpointID, 10000, "sess-perf")
	accepted, timings := profileLegacyIngest(ctx, t, store, orgID, events, true)
	timings.report(t, "legacy-pipeline", len(events))
	if accepted != len(events) {
		t.Fatalf("accepted = %d，期望 %d", accepted, len(events))
	}
}

func judgmentSettingsForPerf(t *testing.T, store *Store, orgID string, enabled bool) bool {
	t.Helper()
	if !enabled {
		return false
	}
	settings := judgment.DefaultSettings()
	settings.AsyncEnabled = true
	if _, err := store.SaveJudgmentSettings(context.Background(), orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	return true
}

// TestIngestPerfPhaseAttribution derives the post-optimization cost split by
// toggling memory/judgment and by timing the insert statement alone.
func TestIngestPerfPhaseAttribution(t *testing.T) {
	if !*ingestPerf {
		t.Skip("设置 -ingest-perf 运行性能测试")
	}
	store := newPerfStore(t)
	ctx := context.Background()
	orgID, endpointID := seedPerfOrg(t, store)
	const batchSize = 10000

	// Insert-only path: resolve nothing, no session, no derivations.
	insertEvents := buildPerfEvents(endpointID, batchSize, "")
	for i := range insertEvents {
		insertEvents[i].EventID = fmt.Sprintf("insert-%06d", i)
	}
	insertStart := time.Now()
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if _, err := insertRuntimeEventsBatch(ctx, tx, orgID, insertEvents); err != nil {
		t.Fatalf("insertRuntimeEventsBatch: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	insertOnly := time.Since(insertStart)
	t.Logf("phase insert-only=%s", insertOnly.Round(time.Millisecond))

	type scenario struct {
		name     string
		memory   bool
		judgment bool
	}
	var core, memoryOnly, judgmentOnly time.Duration
	for _, s := range []scenario{
		{"core", false, false},
		{"memory", true, false},
		{"judgment", false, true},
		{"full", true, true},
	} {
		store.ConfigureSessionMemory(s.memory, "redacted_excerpt")
		setPerfJudgment(ctx, t, store, orgID, s.judgment)
		events := buildPerfEvents(endpointID, batchSize, "sess-phase-"+s.name)
		for i := range events {
			events[i].EventID = fmt.Sprintf("%s-%06d", s.name, i)
		}
		start := time.Now()
		n, err := store.IngestEvents(ctx, orgID, events)
		elapsed := time.Since(start)
		if err != nil || n != len(events) {
			t.Fatalf("%s IngestEvents n=%d err=%v", s.name, n, err)
		}
		switch s.name {
		case "core":
			core = elapsed
		case "memory":
			memoryOnly = elapsed
		case "judgment":
			judgmentOnly = elapsed
		}
		t.Logf("phase %-8s=%s", s.name, elapsed.Round(time.Millisecond))
	}
	t.Logf("phase derived asset+ensure+bind≈%s memory≈%s judgment≈%s",
		(core - insertOnly).Round(time.Millisecond),
		(memoryOnly - core).Round(time.Millisecond),
		(judgmentOnly - core).Round(time.Millisecond))
}

func setPerfJudgment(ctx context.Context, t *testing.T, store *Store, orgID string, enabled bool) {
	t.Helper()
	if !enabled {
		if _, err := store.pool.Exec(ctx, `DELETE FROM runtime_judgment_settings WHERE organization_id = $1`, orgID); err != nil {
			t.Fatalf("disable judgment: %v", err)
		}
		return
	}
	settings := judgment.DefaultSettings()
	settings.AsyncEnabled = true
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
}

// TestIngestPerfOptimized10K measures the batched pipeline end to end with
// session memory and continuous judgment enabled (worst case).
func TestIngestPerfOptimized10K(t *testing.T) {
	if !*ingestPerf {
		t.Skip("设置 -ingest-perf 运行性能测试")
	}
	store := newPerfStore(t)
	ctx := context.Background()
	orgID, endpointID := seedPerfOrg(t, store)
	judgmentSettingsForPerf(t, store, orgID, true)

	events := buildPerfEvents(endpointID, 10000, "sess-perf-opt")
	start := time.Now()
	n, err := store.IngestEvents(ctx, orgID, events)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	if n != len(events) {
		t.Fatalf("accepted = %d，期望 %d", n, len(events))
	}
	t.Logf("optimized-10k total=%s throughput=%.0f events/s", elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds())
}

// TestIngestPerf100KSingleBatch measures one 100K IngestEvents transaction.
// The previous per-event pipeline exceeded the 10 minute timeout at this size.
func TestIngestPerf100KSingleBatch(t *testing.T) {
	if !*ingestPerf {
		t.Skip("设置 -ingest-perf 运行性能测试")
	}
	store := newPerfStore(t)
	ctx := context.Background()
	orgID, endpointID := seedPerfOrg(t, store)
	judgmentSettingsForPerf(t, store, orgID, true)

	events := buildPerfEvents(endpointID, 100000, "sess-perf-single-100k")
	for i := range events {
		events[i].EventID = fmt.Sprintf("single-%06d", i)
	}
	start := time.Now()
	n, err := store.IngestEvents(ctx, orgID, events)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	if n != len(events) {
		t.Fatalf("accepted = %d，期望 %d", n, len(events))
	}
	t.Logf("optimized-100k-single total=%s throughput=%.0f events/s", elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds())
}

// TestIngestPerf100KBatched measures 100K events delivered as ten 10K batches,
// the shape used by the Agent spool drain.
func TestIngestPerf100KBatched(t *testing.T) {
	if !*ingestPerf {
		t.Skip("设置 -ingest-perf 运行性能测试")
	}
	store := newPerfStore(t)
	ctx := context.Background()
	orgID, endpointID := seedPerfOrg(t, store)
	judgmentSettingsForPerf(t, store, orgID, true)

	const (
		batchSize = 10000
		batches   = 10
	)
	start := time.Now()
	total := 0
	for batch := 0; batch < batches; batch++ {
		events := buildPerfEvents(endpointID, batchSize, "sess-perf-100k")
		for i := range events {
			events[i].EventID = fmt.Sprintf("batch-%02d-%06d", batch, i)
			events[i].Sequence = int64(batch*batchSize + i + 1)
			events[i].ObservedAt = events[i].ObservedAt.Add(time.Duration(batch*batchSize) * time.Second)
		}
		batchStart := time.Now()
		n, err := store.IngestEvents(ctx, orgID, events)
		elapsed := time.Since(batchStart)
		if err != nil {
			t.Fatalf("batch %d IngestEvents: %v", batch, err)
		}
		if n != len(events) {
			t.Fatalf("batch %d accepted = %d，期望 %d", batch, n, len(events))
		}
		total += n
		t.Logf("optimized-100k batch=%02d events=%d total=%s throughput=%.0f events/s", batch, n, elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds())
	}
	elapsed := time.Since(start)
	t.Logf("optimized-100k total=%s accepted=%d throughput=%.0f events/s", elapsed.Round(time.Millisecond), total, float64(total)/elapsed.Seconds())
}

// TestIngestPerf500KBatched measures the 500K-event shape used by long
// sessions: fifty 10K batches with session memory enabled, followed by a
// bounded snapshot. It is opt-in because it writes 500K rows.
func TestIngestPerf500KBatched(t *testing.T) {
	if !*ingestPerf {
		t.Skip("设置 -ingest-perf 运行性能测试")
	}
	store := newPerfStore(t)
	ctx := context.Background()
	orgID, endpointID := seedPerfOrg(t, store)
	settings := judgment.DefaultSettings()
	settings.DataPolicy = "redacted_excerpt"
	settings.SessionMemory.Enabled = true
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}

	const (
		batchSize = 10000
		batches   = 50
	)
	start := time.Now()
	total := 0
	for batch := 0; batch < batches; batch++ {
		events := buildPerfEvents(endpointID, batchSize, "sess-perf-500k")
		for i := range events {
			events[i].EventID = fmt.Sprintf("five-%03d-%06d", batch, i)
			events[i].Sequence = int64(batch*batchSize + i + 1)
			events[i].ObservedAt = events[i].ObservedAt.Add(time.Duration(batch*batchSize) * time.Second)
		}
		n, err := store.IngestEvents(ctx, orgID, events)
		if err != nil || n != len(events) {
			t.Fatalf("batch %d IngestEvents n=%d err=%v", batch, n, err)
		}
		total += n
	}
	elapsed := time.Since(start)
	t.Logf("optimized-500k total=%s accepted=%d throughput=%.0f events/s", elapsed.Round(time.Millisecond), total, float64(total)/elapsed.Seconds())

	if _, err := store.pool.Exec(ctx, `ANALYZE runtime_session_memory_events`); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-perf-500k")
	snapshotStart := time.Now()
	if _, err := store.SessionMemorySnapshotLimit(ctx, orgID, session.ID, 200); err != nil {
		t.Fatalf("SessionMemorySnapshotLimit: %v", err)
	}
	t.Logf("optimized-500k snapshot200=%s", time.Since(snapshotStart).Round(time.Millisecond))
	warmStart := time.Now()
	if _, err := store.SessionMemorySnapshotLimit(ctx, orgID, session.ID, 200); err != nil {
		t.Fatalf("SessionMemorySnapshotLimit warm: %v", err)
	}
	t.Logf("optimized-500k snapshot200-warm=%s", time.Since(warmStart).Round(time.Millisecond))
}
