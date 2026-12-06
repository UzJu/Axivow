// Agent 升级计划 e2e 的测试库与端点播种辅助。测试使用专用库
// axivow_test_agentgrpc：用例会 DROP SCHEMA 并重跑迁移，不能与
// backend/internal/storage/postgres 共用 axivow_test（go test 默认并行跑包）。
package agentgrpc_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func rolloutE2EConfig() postgres.Config {
	return postgres.Config{
		Host: "127.0.0.1", Port: 5432, Database: "axivow_test_agentgrpc",
		User: "axivow", Password: "axivow_local_dev", SSLMode: "disable",
	}
}

// ensureRolloutE2EDatabase 确认专用测试库已存在，不存在时用同一账号创建。
// 维护库优先 postgres，不可用时回退 axivow_test；无 CREATEDB 权限时跳过并
// 明确说明需要 DBA 创建，而不是伪造通过。
func ensureRolloutE2EDatabase(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	cfg := rolloutE2EConfig()
	var admin *sql.DB
	for _, maintenance := range []string{"postgres", "axivow_test"} {
		maintenanceCfg := cfg
		maintenanceCfg.Database = maintenance
		candidate, err := sql.Open("pgx", maintenanceCfg.DSN())
		if err != nil {
			continue
		}
		if err := candidate.PingContext(ctx); err != nil {
			candidate.Close()
			continue
		}
		admin = candidate
		break
	}
	if admin == nil {
		t.Skipf("跳过：无法连接 PostgreSQL 维护库以确认测试库 %s 是否存在", cfg.Database)
	}
	defer admin.Close()
	var exists bool
	if err := admin.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, cfg.Database).Scan(&exists); err != nil {
		t.Fatalf("查询测试库是否存在: %v", err)
	}
	if exists {
		return
	}
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+pgx.Identifier{cfg.Database}.Sanitize()); err != nil {
		t.Skipf("跳过：账号 %s 无权限创建测试库 %s，需要 DBA 预先创建: %v", cfg.User, cfg.Database, err)
	}
}

func newRolloutE2EStore(t *testing.T) (*postgres.Store, *sql.DB) {
	t.Helper()
	ensureRolloutE2EDatabase(t)
	cfg := rolloutE2EConfig()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS sandbox CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	if err := postgres.Migrate(cfg, "../../../migrations"); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
	store, err := postgres.New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	t.Cleanup(store.Close)
	return store, db
}

func writeRolloutReleaseIndex(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	index := `releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "sha-0.5.0"
    signing_identity: "e2e"
    min_agent_version: "0.4.0"
    min_source_version: "0.4.0"
    mods_bundle_sha256: ""
    release_notes: ""
  - version: "0.4.6"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.4.6-darwin-arm64.tar.gz
    file_sha256: "sha-0.4.6"
    signing_identity: "e2e"
    min_agent_version: "0.4.0"
    min_source_version: "0.4.0"
    mods_bundle_sha256: ""
    release_notes: ""
`
	if err := os.WriteFile(filepath.Join(dir, "release-index.yaml"), []byte(index), 0o600); err != nil {
		t.Fatalf("写入 release-index: %v", err)
	}
	return dir
}

func seedRolloutEndpoint(t *testing.T, store *postgres.Store, db *sql.DB, hostname, agentVersion, bearerToken string) (endpointID, groupID string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT INTO organizations (id, name) VALUES ($1, 'e2e') ON CONFLICT DO NOTHING`, rolloutE2EOrgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	group, err := store.CreateEndpointGroup(ctx, rolloutE2EOrgID, inventory.EndpointGroupCreate{Name: "wave-" + hostname})
	if err != nil {
		t.Fatalf("CreateEndpointGroup: %v", err)
	}
	codeHash := "enroll-" + group.ID + "-" + hostname
	if _, err := store.CreateEnrollmentToken(ctx, rolloutE2EOrgID, codeHash, "darwin", &group.ID, time.Now().Add(time.Hour), rolloutE2EActorID); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	endpoint, err := store.EnrollAgent(ctx, rolloutE2EOrgID, codeHash, inventory.AgentEnrollment{
		Hostname: hostname, OS: "darwin", Architecture: "arm64", AgentVersion: agentVersion,
		InstallationID: "inst-" + hostname, TokenHash: identity.HashToken(bearerToken),
	})
	if err != nil {
		t.Fatalf("EnrollAgent: %v", err)
	}
	return endpoint.ID, group.ID
}
