package postgres

import (
	"context"
	"database/sql"
	"testing"
)

// testDBConfig points at the local development test database. The password is
// a local-only development value, not a production secret.
const testDBPassword = "axivow_local_dev"

func testConfig() Config {
	return Config{
		Host:     "127.0.0.1",
		Port:     5432,
		Database: "axivow_test",
		User:     "axivow",
		Password: testDBPassword,
		SSLMode:  "disable",
	}
}

func testDSN() string {
	return "postgres://axivow:" + testDBPassword + "@127.0.0.1:5432/axivow_test?sslmode=disable"
}

// resetTestSchema drops and recreates the public schema, then applies
// migrations, giving each test a clean database.
func resetTestSchema(t *testing.T) {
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
	if _, err := db.ExecContext(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	if err := Migrate(testConfig(), "../../../migrations"); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	resetTestSchema(t)
	store, err := New(context.Background(), testConfig())
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	store.ConfigureSessionMemory(true, "redacted_excerpt")
	t.Cleanup(store.Close)
	return store
}
