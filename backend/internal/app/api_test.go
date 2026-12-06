package app

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func testConfig() postgres.Config {
	return postgres.Config{
		Host:     "127.0.0.1",
		Port:     5432,
		Database: "axivow_test_app",
		User:     "axivow",
		Password: "axivow_local_dev",
		SSLMode:  "disable",
	}
}

func newTestStore(t *testing.T) identity.Store {
	t.Helper()
	ctx := context.Background()
	cfg := testConfig()

	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	db.Close()

	if err := postgres.Migrate(cfg, "../../migrations"); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
	store, err := postgres.New(ctx, cfg)
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	t.Cleanup(store.Close)
	return store
}

func TestDefaultAdminMustChangePassword(t *testing.T) {
	store := newTestStore(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	if err := ensureBootstrapped(ctx, store, logger); err != nil {
		t.Fatalf("ensureBootstrapped: %v", err)
	}

	org, err := store.GetOrganization(ctx)
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	admin, err := store.GetUserByUsername(ctx, org.ID, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(admin): %v", err)
	}
	if !admin.MustChangePassword {
		t.Fatal("默认管理员未强制首次改密")
	}
	if admin.Role != identity.RolePlatformAdmin {
		t.Fatalf("默认管理员角色 = %s，期望 platform_admin", admin.Role)
	}
	if !identity.VerifyPassword(admin.PasswordHash, "123456") {
		t.Fatal("默认管理员初始密码哈希无法通过 123456 校验")
	}

	// A second run must be a no-op: no duplicate admin, no duplicate org.
	if err := ensureBootstrapped(ctx, store, logger); err != nil {
		t.Fatalf("第二次 ensureBootstrapped: %v", err)
	}
	users, _, err := store.ListUsers(ctx, org.ID, "", 100)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("重复 bootstrap 后用户数 = %d，期望 1", len(users))
	}
}
