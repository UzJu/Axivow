package postgres

import (
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
)

func sessionMemoryTableCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRow(`
SELECT count(*) FROM information_schema.tables
WHERE table_schema = 'public'
  AND table_name IN ('runtime_session_memory', 'runtime_session_memory_keys', 'runtime_session_memory_events')`).Scan(&count); err != nil {
		t.Fatalf("查询记忆表: %v", err)
	}
	return count
}

// TestSessionMemoryMigrationUpDown 验证 00036 的 up/down 都可用，且回滚会
// 同时移除三张表与新增索引。
func TestSessionMemoryMigrationUpDown(t *testing.T) {
	resetTestSchema(t)
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	defer db.Close()
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("设置 goose dialect: %v", err)
	}

	if err := goose.DownTo(db, "../../../migrations", 35); err != nil {
		t.Fatalf("回滚到 35: %v", err)
	}
	if count := sessionMemoryTableCount(t, db); count != 0 {
		t.Fatalf("回滚后仍有 %d 张记忆表", count)
	}
	var indexCount int
	if err := db.QueryRow(`SELECT count(*) FROM pg_indexes
WHERE schemaname = 'public' AND indexname = 'runtime_events_org_session_recent_idx'`).Scan(&indexCount); err != nil {
		t.Fatalf("查询 runtime_events 索引: %v", err)
	}
	if indexCount != 0 {
		t.Fatal("回滚后 runtime_events_org_session_recent_idx 仍然存在")
	}

	if err := goose.UpTo(db, "../../../migrations", 36); err != nil {
		t.Fatalf("升级到 36: %v", err)
	}
	if count := sessionMemoryTableCount(t, db); count != 3 {
		t.Fatalf("升级后记忆表数 = %d，期望 3", count)
	}
	if err := db.QueryRow(`SELECT count(*) FROM pg_indexes
WHERE schemaname = 'public' AND indexname = 'runtime_events_org_session_recent_idx'`).Scan(&indexCount); err != nil {
		t.Fatalf("查询 runtime_events 索引: %v", err)
	}
	if indexCount != 1 {
		t.Fatal("升级后缺少 runtime_events_org_session_recent_idx")
	}
}
