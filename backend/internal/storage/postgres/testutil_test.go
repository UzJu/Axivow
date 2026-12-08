package postgres

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// testDBConfig points at the local development test database. The password is
// a local-only development value, not a production secret.
const testDBPassword = "axivow_local_dev"

// testDatabaseName 默认 axivow_test；并行测试进程可通过 AXIVOW_TEST_DB
// 指向独立测试库，避免多个进程同时 DROP SCHEMA 互相干扰。
func testDatabaseName() string {
	if name := os.Getenv("AXIVOW_TEST_DB"); name != "" {
		return name
	}
	return "axivow_test"
}

func testConfig() Config {
	if fixturePort := os.Getenv("AXIVOW_MIGRATION_COMPAT_PORT"); fixturePort != "" {
		port, _ := strconv.Atoi(fixturePort)
		return Config{Host: "127.0.0.1", Port: port, Database: "compat_versions_cases", User: "postgres", SSLMode: "disable"}
	}
	return Config{
		Host:     "127.0.0.1",
		Port:     5432,
		Database: testDatabaseName(),
		User:     "axivow",
		Password: testDBPassword,
		SSLMode:  "disable",
	}
}

func testDSN() string {
	return testConfig().DSN()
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
	if os.Getenv("AXIVOW_MIGRATION_COMPAT_PORT") != "" {
		var directory string
		if err := db.QueryRowContext(ctx, "SHOW data_directory").Scan(&directory); err != nil {
			t.Fatal(err)
		}
		fixture := os.Getenv("AXIVOW_MIGRATION_COMPAT_DATA")
		if fixture == "" || !strings.EqualFold(filepath.Clean(directory), filepath.Clean(fixture)) {
			t.Fatalf("refusing to reset unrelated fixture: %q", directory)
		}
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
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
