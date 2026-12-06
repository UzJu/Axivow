package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// newSummaryTestStore applies all committed migrations, including the
// organization runtime-settings row required by summary version writes.
func newSummaryTestStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		db.Close()
		t.Fatalf("重置测试库: %v", err)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		db.Close()
		t.Fatalf("设置 goose dialect: %v", err)
	}
	if err := goose.Up(db, "../../../migrations"); err != nil {
		db.Close()
		t.Fatalf("迁移测试库: %v", err)
	}
	db.Close()
	store, err := New(ctx, testConfig())
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	store.ConfigureSessionMemory(true, "redacted_excerpt")
	t.Cleanup(store.Close)
	return store
}

func summarySeedSession(t *testing.T, store *Store, orgID, nativeSessionID, hostname string) string {
	t.Helper()
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, orgID, "org-"+nativeSessionID, "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: hostname, OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, nativeSessionID)
	events := []runtime.Event{
		memoryTestEvent(base, nativeSessionID+"-seed", 1, "UserPromptSubmit",
			time.Date(2026, 11, 3, 4, 0, 0, 0, time.UTC), map[string]any{"prompt": "summarize this session"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	return memoryTestSession(t, store, ctx, orgID, nativeSessionID).ID
}

func summaryInsertProjection(t *testing.T, store *Store, orgID, sessionID, eventID string, sequence int64, at time.Time) {
	t.Helper()
	_, err := store.pool.Exec(context.Background(), `
INSERT INTO runtime_session_memory_events
  (organization_id, session_id, event_id, observed_at, sequence, event_kind,
   tool_name, path_dir, url_host, command_digest, excerpt, coverage)
VALUES ($1, $2, $3, $4, $5, 'tool', 'Bash', '/tmp', 'api.example.com', '', $6, '[]'::jsonb)`,
		orgID, sessionID, eventID, at, sequence, "excerpt-"+eventID)
	if err != nil {
		t.Fatalf("插入投影 %s: %v", eventID, err)
	}
}

func TestSummarySegmentRespectsWatermarkAndTarget(t *testing.T) {
	store := newSummaryTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d1"
	sessionID := summarySeedSession(t, store, orgID, "sess-summary-segment", "host-summary-segment")
	t0 := time.Date(2026, 11, 3, 4, 10, 0, 0, time.UTC)
	for i := int64(2); i <= 6; i++ {
		summaryInsertProjection(t, store, orgID, sessionID, "seg-"+string(rune('0'+i)), i, t0.Add(time.Duration(i)*time.Minute))
	}
	if _, err := store.pool.Exec(ctx, `
UPDATE runtime_session_memory SET summary_through_sequence = 1
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID); err != nil {
		t.Fatalf("设置水位: %v", err)
	}
	segment, ok, err := store.SummarySegment(ctx, orgID, sessionID, 1, 4, 50, 65536)
	if err != nil || !ok {
		t.Fatalf("SummarySegment ok=%v err=%v", ok, err)
	}
	if len(segment.Events) != 3 {
		t.Fatalf("events = %d，期望 3: %+v", len(segment.Events), segment.Events)
	}
	ids := []string{segment.Events[0].EventID, segment.Events[1].EventID, segment.Events[2].EventID}
	want := []string{"seg-2", "seg-3", "seg-4"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("事件 = %+v，期望 %+v（不得读取目标水位之后或已覆盖事件）", ids, want)
		}
	}
	if segment.ToSequence != 4 {
		t.Fatalf("to_sequence = %d", segment.ToSequence)
	}
	if segment.SourceHash == "" {
		t.Fatal("缺少 source hash")
	}
}

func TestSaveSummaryVersionAppendsAndNeverRewrites(t *testing.T) {
	store := newSummaryTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d2"
	sessionID := summarySeedSession(t, store, orgID, "sess-summary-version", "host-summary-version")

	first, err := store.SaveSummaryVersion(ctx, memory.SummaryVersion{
		OrganizationID: orgID, SessionID: sessionID, Kind: memory.SummaryKindSegment,
		FromSequence: 1, ToSequence: 3, SourceHash: "hash-1",
		Summary: "第一段", Claims: []memory.SummaryClaim{{ClaimID: "c1", Text: "编辑后端文件", EvidenceEventIDs: []string{"e1"}}},
		PromptVersion: memory.SummaryPromptVersion, CreatedAt: time.Now().UTC(),
	})
	if err != nil || !first.Available || first.Version != 1 {
		t.Fatalf("第一版: %+v err=%v", first, err)
	}
	second, err := store.SaveSummaryVersion(ctx, memory.SummaryVersion{
		OrganizationID: orgID, SessionID: sessionID, Kind: memory.SummaryKindSegment,
		FromSequence: 4, ToSequence: 6, SourceHash: "hash-2",
		Summary: "第二段", Claims: []memory.SummaryClaim{{ClaimID: "c2", Text: "访问外部主机", EvidenceEventIDs: []string{"e4"}}},
		PromptVersion: memory.SummaryPromptVersion, CreatedAt: time.Now().UTC(),
	})
	if err != nil || second.Version != 2 {
		t.Fatalf("第二版: %+v err=%v", second, err)
	}
	var versionCount int
	var currentVersion int
	var through int64
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM runtime_session_memory_versions WHERE organization_id = $1 AND session_id = $2`,
		orgID, sessionID).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if versionCount != 2 {
		t.Fatalf("版本数 = %d，期望 2", versionCount)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT summary_version, summary_through_sequence FROM runtime_session_memory
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(&currentVersion, &through); err != nil {
		t.Fatal(err)
	}
	if currentVersion != 2 || through != 6 {
		t.Fatalf("水位 version=%d through=%d", currentVersion, through)
	}

	// 旧分段不得回写。
	if _, err := store.SaveSummaryVersion(ctx, memory.SummaryVersion{
		OrganizationID: orgID, SessionID: sessionID, Kind: memory.SummaryKindSegment,
		ToSequence: 5, SourceHash: "hash-stale", Summary: "过期", PromptVersion: memory.SummaryPromptVersion,
	}); !errors.Is(err, memory.ErrSummaryStale) {
		t.Fatalf("过期分段应返回 ErrSummaryStale: %v", err)
	}

	// 同一 source_hash 幂等返回既有版本，不追加。
	duplicate, err := store.SaveSummaryVersion(ctx, memory.SummaryVersion{
		OrganizationID: orgID, SessionID: sessionID, Kind: memory.SummaryKindSegment,
		FromSequence: 4, ToSequence: 6, SourceHash: "hash-2",
		Summary: "第二段", PromptVersion: memory.SummaryPromptVersion, CreatedAt: time.Now().UTC(),
	})
	if err != nil || duplicate.Version != 2 {
		t.Fatalf("重复 source_hash: %+v err=%v", duplicate, err)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM runtime_session_memory_versions WHERE organization_id = $1 AND session_id = $2`,
		orgID, sessionID).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if versionCount != 2 {
		t.Fatalf("幂等后版本数 = %d", versionCount)
	}
}

func TestSessionMemorySummaryLatestScopedAndDegraded(t *testing.T) {
	store := newSummaryTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d3"
	sessionID := summarySeedSession(t, store, orgID, "sess-summary-read", "host-summary-read")

	empty, err := store.SessionMemorySummary(ctx, orgID, sessionID)
	if err != nil {
		t.Fatalf("无版本读取: %v", err)
	}
	if empty.Available {
		t.Fatal("无成功版本时 Available 必须为 false")
	}

	coverage := json.RawMessage(`{"degraded_reasons":["segment_truncated"]}`)
	if _, err := store.SaveSummaryVersion(ctx, memory.SummaryVersion{
		OrganizationID: orgID, SessionID: sessionID, Kind: memory.SummaryKindSegment,
		FromSequence: 1, ToSequence: 2, SourceHash: "read-hash", Summary: "摘要",
		Claims:   []memory.SummaryClaim{{ClaimID: "c1", Text: "执行命令", EvidenceEventIDs: []string{"e1"}}},
		Coverage: coverage, ModelProfile: "profile", ModelName: "model",
		PromptVersion: memory.SummaryPromptVersion, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("保存版本: %v", err)
	}
	snapshot, err := store.SessionMemorySummary(ctx, orgID, sessionID)
	if err != nil {
		t.Fatalf("SessionMemorySummary: %v", err)
	}
	if !snapshot.Available || snapshot.Version != 1 || snapshot.Summary != "摘要" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if len(snapshot.Claims) != 1 || snapshot.Claims[0].ClaimID != "c1" {
		t.Fatalf("claims = %+v", snapshot.Claims)
	}
	if len(snapshot.DegradedReasons) != 1 || snapshot.DegradedReasons[0] != "segment_truncated" {
		t.Fatalf("degraded = %+v", snapshot.DegradedReasons)
	}
	if snapshot.VersionID != sessionID+"#v1" {
		t.Fatalf("version id = %q", snapshot.VersionID)
	}

	otherOrg := "00000000-0000-4000-8000-0000000000d4"
	if _, err := store.SessionMemorySummary(ctx, otherOrg, sessionID); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("跨组织读取应返回 ErrNotFound: %v", err)
	}

	store.ConfigureSessionMemory(false, "")
	if _, err := store.SessionMemorySummary(ctx, orgID, sessionID); !errors.Is(err, memory.ErrDisabled) {
		t.Fatalf("关闭时应返回 ErrDisabled: %v", err)
	}
}

func TestSummaryJobClaimSingleActiveAndBackoff(t *testing.T) {
	store := newSummaryTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d5"
	sessionID := summarySeedSession(t, store, orgID, "sess-summary-job", "host-summary-job")

	if err := store.EnqueueSummaryJob(ctx, orgID, sessionID, "ingest", 5, nil); err != nil {
		t.Fatalf("EnqueueSummaryJob: %v", err)
	}
	// 同一会话已有 pending 时再次入队被合并。
	if err := store.EnqueueSummaryJob(ctx, orgID, sessionID, "ingest", 8, nil); err != nil {
		t.Fatalf("第二次入队: %v", err)
	}
	job, err := store.ClaimSummaryJob(ctx, "worker-a")
	if err != nil {
		t.Fatalf("ClaimSummaryJob: %v", err)
	}
	if job.Attempt != 1 || job.TargetSequence != 5 || job.AfterSequence != 0 {
		t.Fatalf("job = %+v", job)
	}
	var active int
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM runtime_session_memory_jobs
WHERE organization_id = $1 AND session_id = $2 AND status IN ('pending','running')`,
		orgID, sessionID).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 {
		t.Fatalf("活动任务数 = %d，期望 1", active)
	}
	if _, err := store.ClaimSummaryJob(ctx, "worker-b"); !errors.Is(err, memory.ErrNoSummaryJob) {
		t.Fatalf("running 不应被立即重复领取: %v", err)
	}
	if calls, err := store.SummaryCallCount(ctx, orgID, sessionID); err != nil || calls != 1 {
		t.Fatalf("call count = %d err=%v", calls, err)
	}
	if err := store.CompleteSummaryJob(ctx, orgID, job.ID); err != nil {
		t.Fatalf("CompleteSummaryJob: %v", err)
	}

	// 失败退避：未到 available_at 不可领取。
	if err := store.EnqueueSummaryJob(ctx, orgID, sessionID, "ingest", 9, nil); err != nil {
		t.Fatalf("再次入队: %v", err)
	}
	job, err = store.ClaimSummaryJob(ctx, "worker-a")
	if err != nil {
		t.Fatalf("ClaimSummaryJob: %v", err)
	}
	future := time.Now().UTC().Add(10 * time.Minute)
	if err := store.FailSummaryJob(ctx, orgID, job.ID, "model_unavailable", future); err != nil {
		t.Fatalf("FailSummaryJob: %v", err)
	}
	if _, err := store.ClaimSummaryJob(ctx, "worker-b"); !errors.Is(err, memory.ErrNoSummaryJob) {
		t.Fatalf("退避期内不应领取: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
UPDATE runtime_session_memory_jobs SET available_at = now() - interval '1 second'
WHERE organization_id = $1 AND id = $2`, orgID, job.ID); err != nil {
		t.Fatal(err)
	}
	job, err = store.ClaimSummaryJob(ctx, "worker-b")
	if err != nil {
		t.Fatalf("退避后领取: %v", err)
	}
	if job.Attempt != 2 {
		t.Fatalf("attempt = %d，期望 2", job.Attempt)
	}
	if err := store.FailSummaryJob(ctx, orgID, job.ID, "model_unavailable", time.Time{}); err != nil {
		t.Fatalf("终止失败: %v", err)
	}
	var status string
	var reasons []byte
	if err := store.pool.QueryRow(ctx, `
SELECT j.status, m.degraded_reasons
FROM runtime_session_memory_jobs j
JOIN runtime_session_memory m
  ON m.organization_id = j.organization_id AND m.session_id = j.session_id
WHERE j.organization_id = $1 AND j.id = $2`, orgID, job.ID).Scan(&status, &reasons); err != nil {
		t.Fatal(err)
	}
	if status != memory.SummaryJobDegraded {
		t.Fatalf("终止状态 = %q", status)
	}
	var parsed []string
	if err := json.Unmarshal(reasons, &parsed); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, reason := range parsed {
		if reason == "summary_degraded" {
			found = true
		}
	}
	if !found {
		t.Fatalf("记忆状态未声明摘要降级: %+v", parsed)
	}
}

func TestRetentionCascadesSummaryTables(t *testing.T) {
	store := newSummaryTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d6"
	sessionID := summarySeedSession(t, store, orgID, "sess-summary-retention", "host-summary-retention")
	if _, err := store.SaveSummaryVersion(ctx, memory.SummaryVersion{
		OrganizationID: orgID, SessionID: sessionID, Kind: memory.SummaryKindSegment,
		FromSequence: 1, ToSequence: 2, SourceHash: "retention-hash", Summary: "摘要",
		PromptVersion: memory.SummaryPromptVersion, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("保存版本: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
UPDATE runtime_session_memory SET retention_until = now() - interval '1 day'
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteExpiredRuntime(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("DeleteExpiredRuntime: %v", err)
	}
	for _, table := range []string{"runtime_session_memory", "runtime_session_memory_versions", "runtime_session_memory_jobs"} {
		var count int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE session_id = $1`, sessionID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s 未随记忆行清理: %d", table, count)
		}
	}
}

func TestSummaryMigrationUpDown(t *testing.T) {
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(db, "../../../migrations", 40); err != nil {
		t.Fatalf("升级到 40: %v", err)
	}
	assertSummarySchema := func(want bool) {
		t.Helper()
		var tables int
		if err := db.QueryRowContext(ctx, `
SELECT count(*) FROM information_schema.tables
WHERE table_schema = 'public'
  AND table_name IN ('runtime_session_memory_versions', 'runtime_session_memory_jobs')`).Scan(&tables); err != nil {
			t.Fatal(err)
		}
		var columns int
		if err := db.QueryRowContext(ctx, `
SELECT count(*) FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'runtime_session_memory'
  AND column_name IN ('summary_through_sequence', 'summary_through_observed_at', 'summary_version', 'summary_updated_at')`).Scan(&columns); err != nil {
			t.Fatal(err)
		}
		wantInt := 0
		if want {
			wantInt = 2
		}
		if tables != wantInt {
			t.Fatalf("新表数 = %d，期望 %d", tables, wantInt)
		}
		wantCols := 0
		if want {
			wantCols = 4
		}
		if columns != wantCols {
			t.Fatalf("summary 列数 = %d，期望 %d", columns, wantCols)
		}
	}
	assertSummarySchema(true)
	if err := goose.DownTo(db, "../../../migrations", 39); err != nil {
		t.Fatalf("回滚到 39: %v", err)
	}
	assertSummarySchema(false)
	if err := goose.UpTo(db, "../../../migrations", 40); err != nil {
		t.Fatalf("重新升级到 40: %v", err)
	}
	assertSummarySchema(true)
}
