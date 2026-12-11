package postgres

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"os"
	"strconv"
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

// testEnv 返回测试环境变量覆盖值；AXIVOW_TEST_* 只影响本地/CI 测试连接，
// 不参与 Backend 运行时配置（测试进程也允许并行指向独立实例）。
func testEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func testConfig() Config {
	port := 5432
	if v, err := strconv.Atoi(testEnv("AXIVOW_TEST_PG_PORT", "")); err == nil {
		port = v
	}
	return Config{
		Host:     testEnv("AXIVOW_TEST_PG_HOST", "127.0.0.1"),
		Port:     port,
		Database: testDatabaseName(),
		User:     testEnv("AXIVOW_TEST_PG_USER", "axivow"),
		Password: testEnv("AXIVOW_TEST_PG_PASSWORD", testDBPassword),
		SSLMode:  "disable",
	}
}

func testDSN() string {
	cfg := testConfig()
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(cfg.User, cfg.Password),
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:     "/" + cfg.Database,
		RawQuery: "sslmode=" + cfg.SSLMode,
	}
	return u.String()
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
