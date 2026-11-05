package postgres

import (
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
)

func judgmentCoverageColumnExists(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`
SELECT count(*) FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'runtime_judgments'
  AND column_name = 'context_coverage'`).Scan(&count); err != nil {
		t.Fatalf("查询 context_coverage 列: %v", err)
	}
	return count == 1
}

// TestRuntimeJudgmentCoverageMigrationUpDown 验证 00037 的 up/down 都可用。
func TestRuntimeJudgmentCoverageMigrationUpDown(t *testing.T) {
	resetTestSchema(t)
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	defer db.Close()
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("设置 goose dialect: %v", err)
	}

	if err := goose.DownTo(db, "../../../migrations", 36); err != nil {
		t.Fatalf("回滚到 36: %v", err)
	}
	if judgmentCoverageColumnExists(t, db) {
		t.Fatal("回滚后 context_coverage 仍然存在")
	}

	if err := goose.UpTo(db, "../../../migrations", 37); err != nil {
		t.Fatalf("升级到 37: %v", err)
	}
	if !judgmentCoverageColumnExists(t, db) {
		t.Fatal("升级后缺少 context_coverage 列")
	}
	var defaultLiteral string
	if err := db.QueryRow(`
SELECT COALESCE(column_default, '') FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'runtime_judgments'
  AND column_name = 'context_coverage'`).Scan(&defaultLiteral); err != nil {
		t.Fatalf("查询列默认值: %v", err)
	}
	if defaultLiteral == "" {
		t.Fatal("context_coverage 缺少默认值")
	}
}
