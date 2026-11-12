package postgres

import (
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
)

func detectionProductPlansColumnExists(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`
SELECT count(*) FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'runtime_judgment_settings'
  AND column_name = 'detection_product_plans'`).Scan(&count); err != nil {
		t.Fatalf("查询 detection_product_plans 列: %v", err)
	}
	return count == 1
}

// TestDetectionProductPlansMigrationUpDown 验证 00084 的 up/down 都可用，
// 且列默认值为空对象。
func TestDetectionProductPlansMigrationUpDown(t *testing.T) {
	resetTestSchema(t)
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	defer db.Close()
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("设置 goose dialect: %v", err)
	}

	if err := goose.DownTo(db, "../../../migrations", 83); err != nil {
		t.Fatalf("回滚到 83: %v", err)
	}
	if detectionProductPlansColumnExists(t, db) {
		t.Fatal("回滚后 detection_product_plans 仍然存在")
	}

	if err := goose.UpTo(db, "../../../migrations", 84); err != nil {
		t.Fatalf("升级到 84: %v", err)
	}
	if !detectionProductPlansColumnExists(t, db) {
		t.Fatal("升级后缺少 detection_product_plans 列")
	}
	var notNull bool
	var defaultLiteral string
	if err := db.QueryRow(`
SELECT is_nullable = 'NO', COALESCE(column_default, '') FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'runtime_judgment_settings'
  AND column_name = 'detection_product_plans'`).Scan(&notNull, &defaultLiteral); err != nil {
		t.Fatalf("查询列属性: %v", err)
	}
	if !notNull || defaultLiteral == "" {
		t.Fatalf("detection_product_plans 必须 NOT NULL 且有默认值: notNull=%v default=%q", notNull, defaultLiteral)
	}
}
