package postgres

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// newIngestBatchStore resets the shared test database and applies migrations
// from a temporary directory that excludes the in-progress gateway migrations.
// This keeps the batched ingestion tests independent of unrelated schema work.
func newIngestBatchStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	if err := Migrate(testConfig(), tempIngestMigrationDir(t)); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
	store, err := New(ctx, testConfig())
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	store.ConfigureSessionMemory(true, "redacted_excerpt")
	t.Cleanup(store.Close)
	return store
}

func ingestBatchEndpoint(t *testing.T, store *Store, orgID string) string {
	t.Helper()
	endpoint, err := store.CreateEndpoint(context.Background(), orgID, inventory.Endpoint{
		Hostname: "host-ingest-batch", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	return endpoint.ID
}

func batchEvent(endpointID, eventID, sessionID string, seq int64, at time.Time) runtime.Event {
	return runtime.Event{
		InstallationID:  "inst-batch",
		EndpointID:      endpointID,
		EventID:         eventID,
		Sequence:        seq,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		NativeEventName: "PreToolUse",
		ObservedAt:      at,
		NativeSessionID: sessionID,
		OSUserID:        "501",
		AgentInstanceID: "claude-batch",
		SessionIDSource: "native",
	}
}

// TestIngestBatchGroupsMultipleSessions verifies that one batch spanning
// several sessions creates each session once, binds every event to the right
// session row, and keeps the aggregate time range.
func TestIngestBatchGroupsMultipleSessions(t *testing.T) {
	store := newIngestBatchStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b1"
	bootstrapOrg(ctx, t, store, orgID, "org-batch", "admin")
	endpointID := ingestBatchEndpoint(t, store, orgID)

	t0 := time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		batchEvent(endpointID, "a-2", "sess-a", 2, t0.Add(2*time.Minute)),
		batchEvent(endpointID, "b-1", "sess-b", 1, t0.Add(time.Minute)),
		batchEvent(endpointID, "a-1", "sess-a", 1, t0.Add(time.Minute)),
		batchEvent(endpointID, "c-1", "sess-c", 1, t0.Add(3*time.Minute)),
		batchEvent(endpointID, "a-3", "sess-a", 3, t0.Add(3*time.Minute)),
		batchEvent(endpointID, "b-2", "sess-b", 2, t0.Add(4*time.Minute)),
	}
	n, err := store.IngestEvents(ctx, orgID, events)
	if err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	var sessions int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE organization_id = $1`, orgID).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 3 {
		t.Fatalf("agent_sessions = %d，期望 3", sessions)
	}

	want := map[string]struct {
		count int
		first time.Time
		last  time.Time
	}{
		"sess-a": {3, t0.Add(time.Minute), t0.Add(3 * time.Minute)},
		"sess-b": {2, t0.Add(time.Minute), t0.Add(4 * time.Minute)},
		"sess-c": {1, t0.Add(3 * time.Minute), t0.Add(3 * time.Minute)},
	}
	for nativeID, expected := range want {
		var (
			sessionID string
			count     int
			first     time.Time
			last      time.Time
		)
		if err := store.pool.QueryRow(ctx, `
SELECT id, started_at, last_event_at,
       (SELECT count(*) FROM runtime_events e WHERE e.session_id = s.id)
FROM agent_sessions s
WHERE organization_id = $1 AND native_session_id = $2`, orgID, nativeID).Scan(&sessionID, &first, &last, &count); err != nil {
			t.Fatalf("读取会话 %s: %v", nativeID, err)
		}
		if count != expected.count || !first.Equal(expected.first) || !last.Equal(expected.last) {
			t.Fatalf("%s = count %d range [%s,%s]，期望 count %d range [%s,%s]",
				nativeID, count, first, last, expected.count, expected.first, expected.last)
		}
		var unbound int
		if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM runtime_events
WHERE organization_id = $1 AND session_id IS NULL`, orgID).Scan(&unbound); err != nil {
			t.Fatalf("count unbound: %v", err)
		}
		if unbound != 0 {
			t.Fatalf("存在 %d 条未绑定 Session 的事件", unbound)
		}
	}
}

// TestIngestBatchDuplicateEventIDsInOneBatch covers intra-statement conflict
// handling: only the first occurrence of a key is accepted, later duplicates in
// the same and later batches leave the stored row untouched.
func TestIngestBatchDuplicateEventIDsInOneBatch(t *testing.T) {
	store := newIngestBatchStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b2"
	bootstrapOrg(ctx, t, store, orgID, "org-batch-dup", "admin")
	endpointID := ingestBatchEndpoint(t, store, orgID)
	at := time.Date(2026, 11, 3, 2, 0, 0, 0, time.UTC)

	first := batchEvent(endpointID, "dup-1", "sess-dup", 1, at)
	first.NativeEventName = "UserPromptSubmit"
	duplicate := batchEvent(endpointID, "dup-1", "sess-dup", 2, at.Add(time.Second))
	duplicate.NativeEventName = "PostToolUse"
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{first, duplicate}); err != nil || n != 1 {
		t.Fatalf("同批重复事件 n=%d err=%v，期望 n=1", n, err)
	}

	var storedName string
	var storedSequence int64
	var rows int
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM runtime_events WHERE organization_id = $1 AND event_id = 'dup-1'`, orgID).Scan(&rows); err != nil {
		t.Fatalf("count duplicate: %v", err)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT native_event_name, sequence FROM runtime_events
WHERE organization_id = $1 AND event_id = 'dup-1'`, orgID).Scan(&storedName, &storedSequence); err != nil {
		t.Fatalf("read duplicate: %v", err)
	}
	if rows != 1 || storedName != "UserPromptSubmit" || storedSequence != 1 {
		t.Fatalf("重复事件落库 rows=%d name=%s seq=%d，期望 1/UserPromptSubmit/1", rows, storedName, storedSequence)
	}

	replay := duplicate
	replay.NativeEventName = "SessionEnd"
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{replay}); err != nil || n != 0 {
		t.Fatalf("跨批重复事件 n=%d err=%v，期望 n=0", n, err)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT native_event_name FROM runtime_events
WHERE organization_id = $1 AND event_id = 'dup-1'`, orgID).Scan(&storedName); err != nil {
		t.Fatalf("re-read duplicate: %v", err)
	}
	if storedName != "UserPromptSubmit" {
		t.Fatalf("重复事件覆盖了已存事件: %s", storedName)
	}
}

// TestIngestBatchRollsBackOnFailure verifies that a mid-batch failure aborts
// every write: events, sessions and session memory.
func TestIngestBatchRollsBackOnFailure(t *testing.T) {
	store := newIngestBatchStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b3"
	bootstrapOrg(ctx, t, store, orgID, "org-batch-rollback", "admin")
	endpointID := ingestBatchEndpoint(t, store, orgID)
	at := time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)

	valid := batchEvent(endpointID, "ok-1", "sess-rollback", 1, at)
	valid.NormalizedJSON = []byte(`{"tool_name":"Bash"}`)
	broken := batchEvent(endpointID, "bad-1", "sess-rollback", 2, at.Add(time.Second))
	broken.EndpointID = "not-a-uuid"

	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{valid, broken}); err == nil {
		t.Fatal("非法 endpoint 应使整批失败")
	}

	counts := []struct {
		name  string
		query string
	}{
		{"runtime_events", `SELECT count(*) FROM runtime_events WHERE organization_id = $1`},
		{"agent_sessions", `SELECT count(*) FROM agent_sessions WHERE organization_id = $1`},
		{"runtime_session_memory", `SELECT count(*) FROM runtime_session_memory WHERE organization_id = $1`},
		{"runtime_session_memory_events", `SELECT count(*) FROM runtime_session_memory_events WHERE organization_id = $1`},
	}
	for _, item := range counts {
		var count int
		if err := store.pool.QueryRow(ctx, item.query, orgID).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", item.name, err)
		}
		if count != 0 {
			t.Fatalf("%s = %d，事务回滚后期望 0", item.name, count)
		}
	}
}

// TestIngestBatchEmptySessionStaysUnbound verifies events without a native
// session id neither create a session nor bind a session row.
func TestIngestBatchEmptySessionStaysUnbound(t *testing.T) {
	store := newIngestBatchStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b4"
	bootstrapOrg(ctx, t, store, orgID, "org-batch-nosession", "admin")
	endpointID := ingestBatchEndpoint(t, store, orgID)
	at := time.Date(2026, 11, 3, 4, 0, 0, 0, time.UTC)

	event := batchEvent(endpointID, "no-session-1", "", 1, at)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	var sessions, bound int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE organization_id = $1`, orgID).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM runtime_events
WHERE organization_id = $1 AND session_id IS NOT NULL`, orgID).Scan(&bound); err != nil {
		t.Fatalf("count bound: %v", err)
	}
	if sessions != 0 || bound != 0 {
		t.Fatalf("空 NativeSessionID 不应建会话/绑定: sessions=%d bound=%d", sessions, bound)
	}
}

// TestIngestWeakProbeEventsDoNotCreateUnattributedSessions verifies that
// OS-probe / unattributed synthetic events never create empty-product
// ("未归属资产") sessions, and bind to an existing attributed session when one
// uniquely matches.
func TestIngestWeakProbeEventsDoNotCreateUnattributedSessions(t *testing.T) {
	store := newIngestBatchStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b5"
	bootstrapOrg(ctx, t, store, orgID, "org-batch-weak-probe", "admin")
	endpointID := ingestBatchEndpoint(t, store, orgID)
	at := time.Date(2026, 11, 3, 5, 0, 0, 0, time.UTC)

	orphanProbe := runtime.Event{
		InstallationID:  "inst-daemon",
		EndpointID:      endpointID,
		EventID:         "probe-orphan-1",
		Sequence:        1,
		AgentProduct:    "",
		Surface:         "os-probe",
		NativeEventName: "AxivowOSProbe",
		ObservedAt:      at,
		NativeSessionID: "sess-orphan",
		OSUserID:        "",
		AgentInstanceID: "inst-daemon",
		SessionIDSource: "synthetic",
	}
	realHook := runtime.Event{
		InstallationID:  "inst-agy",
		EndpointID:      endpointID,
		EventID:         "agy-hook-1",
		Sequence:        1,
		AgentProduct:    "antigravity",
		Surface:         "cli",
		NativeEventName: "SessionStart",
		ObservedAt:      at.Add(time.Second),
		NativeSessionID: "sess-agy-1",
		OSUserID:        "S-1-5-21-1001",
		AgentInstanceID: "inst-agy",
		SessionIDSource: "native",
	}
	matchedProbe := runtime.Event{
		InstallationID:  "inst-daemon",
		EndpointID:      endpointID,
		EventID:         "probe-matched-1",
		Sequence:        2,
		AgentProduct:    "",
		Surface:         "os-probe",
		NativeEventName: "AxivowOSProbe",
		ObservedAt:      at.Add(2 * time.Second),
		NativeSessionID: "sess-agy-1",
		OSUserID:        "",
		AgentInstanceID: "inst-daemon",
		SessionIDSource: "synthetic",
	}

	n, err := store.IngestEvents(ctx, orgID, []runtime.Event{orphanProbe, realHook, matchedProbe})
	if err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	var sessions int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE organization_id = $1`, orgID).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 1 {
		t.Fatalf("agent_sessions = %d, want 1 (only attributed antigravity session)", sessions)
	}

	var emptyProduct int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM agent_sessions WHERE organization_id = $1 AND agent_product = ''`, orgID).Scan(&emptyProduct); err != nil {
		t.Fatalf("count empty product sessions: %v", err)
	}
	if emptyProduct != 0 {
		t.Fatalf("empty-product sessions = %d, want 0", emptyProduct)
	}

	var orphanBound bool
	if err := store.pool.QueryRow(ctx, `SELECT session_id IS NOT NULL FROM runtime_events WHERE organization_id = $1 AND event_id = 'probe-orphan-1'`, orgID).Scan(&orphanBound); err != nil {
		t.Fatalf("check orphan event: %v", err)
	}
	if orphanBound {
		t.Fatal("orphan os-probe event should remain unbound")
	}

	var matchedProduct string
	if err := store.pool.QueryRow(ctx, `
SELECT s.agent_product FROM runtime_events e
JOIN agent_sessions s ON s.id = e.session_id
WHERE e.organization_id = $1 AND e.event_id = 'probe-matched-1'`, orgID).Scan(&matchedProduct); err != nil {
		t.Fatalf("check matched probe event: %v", err)
	}
	if matchedProduct != "antigravity" {
		t.Fatalf("matched probe bound to product %q, want antigravity", matchedProduct)
	}
}
