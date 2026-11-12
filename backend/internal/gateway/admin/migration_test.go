package admin

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const migrationTestSchemaName = "gwadmin_migration"

// migrationTestSource is the migration that introduces gateway organizations.
const migrationTestSource = "../../../migrations/00082_gateway_multi_tenant.sql"

// preMigrationSchema mirrors the gateway tables before 00082, in an isolated
// schema, with one row per table so backfill and NOT NULL tightening are
// actually exercised.
func preMigrationSchema(a, b string) []string {
	return []string{
		`CREATE TABLE organizations (
			id         uuid PRIMARY KEY,
			name       text NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now()
		)`,
		`INSERT INTO organizations (id, name, created_at) VALUES
			('` + a + `', 'Org A', now() - interval '2 days'),
			('` + b + `', 'Org B', now() - interval '1 day')`,
		`CREATE TABLE gateway_keys (
			key_id         text PRIMARY KEY,
			tenant_id      text NOT NULL,
			app_id         text NOT NULL,
			secret_hash    text NOT NULL,
			allowed_models jsonb NOT NULL DEFAULT '[]',
			disabled       boolean NOT NULL DEFAULT false,
			expires_at     timestamptz,
			created_at     timestamptz NOT NULL DEFAULT now()
		)`,
		`CREATE TABLE gateway_policy_revisions (
			id         bigserial PRIMARY KEY,
			version    text NOT NULL,
			raw        bytea NOT NULL,
			signature  bytea NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now()
		)`,
		`CREATE TABLE gateway_audit (
			event_id    text PRIMARY KEY,
			occurred_at timestamptz NOT NULL DEFAULT now(),
			decision    text NOT NULL,
			payload     jsonb NOT NULL
		)`,
		`CREATE TABLE gateway_config (
			id         smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
			routes     jsonb NOT NULL DEFAULT '[]'::jsonb,
			providers  jsonb NOT NULL DEFAULT '[]'::jsonb,
			updated_at timestamptz NOT NULL DEFAULT now()
		)`,
		`INSERT INTO gateway_config (id) VALUES (1)`,
		`CREATE TABLE gateway_provider_credentials (
			provider_id text PRIMARY KEY,
			sealed      bytea NOT NULL,
			updated_at  timestamptz NOT NULL DEFAULT now()
		)`,
		`CREATE TABLE gateway_traces (
			id            text NOT NULL,
			session_id    text NOT NULL DEFAULT '',
			app_id        text NOT NULL DEFAULT '',
			model         text NOT NULL DEFAULT '',
			status        text NOT NULL DEFAULT '',
			started_at    timestamptz NOT NULL,
			latency_ms    integer NOT NULL DEFAULT 0,
			ttft_ms       integer NOT NULL DEFAULT 0,
			input_tokens  integer NOT NULL DEFAULT 0,
			output_tokens integer NOT NULL DEFAULT 0,
			spans         jsonb NOT NULL DEFAULT '[]',
			findings      jsonb NOT NULL DEFAULT '[]',
			PRIMARY KEY (id, started_at)
		)`,
		`CREATE TABLE gateway_trace_content (
			trace_id   text NOT NULL,
			created_at timestamptz NOT NULL,
			content    bytea NOT NULL,
			PRIMARY KEY (trace_id, created_at)
		)`,
		`CREATE TABLE gateway_request_logs (
			request_id  text PRIMARY KEY,
			captured_at timestamptz NOT NULL DEFAULT now(),
			content     bytea NOT NULL
		)`,
		`INSERT INTO gateway_keys (key_id, tenant_id, app_id, secret_hash) VALUES ('key-1', 'tenant', 'app', 'hash')`,
		`INSERT INTO gateway_policy_revisions (version, raw, signature) VALUES ('1', 'raw', 'sig')`,
		`INSERT INTO gateway_audit (event_id, decision, payload) VALUES ('ev-1', 'allow', '{}')`,
		`INSERT INTO gateway_provider_credentials (provider_id, sealed) VALUES ('openai', 'sealed')`,
		`INSERT INTO gateway_traces (id, started_at) VALUES ('trace-1', now())`,
		`INSERT INTO gateway_trace_content (trace_id, created_at, content) VALUES ('trace-1', now(), 'sealed')`,
		`INSERT INTO gateway_request_logs (request_id, content) VALUES ('req-1', 'sealed')`,
	}
}

func TestGatewayMultiTenantMigrationPG(t *testing.T) {
	ctx := context.Background()
	base, err := pgx.Connect(ctx, gatewayTestDSN)
	if err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	defer base.Close(ctx)
	if err := base.Ping(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := base.Exec(ctx, `DROP SCHEMA IF EXISTS `+migrationTestSchemaName+` CASCADE`); err != nil {
		t.Fatalf("重置迁移测试 schema: %v", err)
	}
	if _, err := base.Exec(ctx, `CREATE SCHEMA `+migrationTestSchemaName); err != nil {
		t.Fatalf("创建迁移测试 schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = base.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+migrationTestSchemaName+` CASCADE`)
	})

	dsn := gatewayTestDSN + "&search_path=" + migrationTestSchemaName
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开迁移测试连接: %v", err)
	}
	defer db.Close()

	for _, stmt := range preMigrationSchema(testOrgA, testOrgB) {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("初始化迁移前 schema: %v\n%s", err, stmt)
		}
	}

	dir := t.TempDir()
	src := filepath.Join("..", "..", "..", "migrations", "00082_gateway_multi_tenant.sql")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读取迁移文件 %s: %v", migrationTestSource, err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(src)), raw, 0o644); err != nil {
		t.Fatalf("复制迁移文件: %v", err)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("设置 goose dialect: %v", err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("执行迁移 00082: %v", err)
	}

	tables := []string{
		"gateway_keys",
		"gateway_config",
		"gateway_policy_revisions",
		"gateway_traces",
		"gateway_trace_content",
		"gateway_request_logs",
		"gateway_audit",
		"gateway_provider_credentials",
	}
	for _, table := range tables {
		var nullable string
		err := db.QueryRowContext(ctx, `
SELECT is_nullable FROM information_schema.columns
WHERE table_schema = $1 AND table_name = $2 AND column_name = 'organization_id'`,
			migrationTestSchemaName, table).Scan(&nullable)
		if err != nil {
			t.Fatalf("%s.organization_id 列缺失: %v", table, err)
		}
		if nullable != "NO" {
			t.Fatalf("%s.organization_id 应为 NOT NULL，得到 is_nullable=%s", table, nullable)
		}
	}

	// Existing rows are backfilled to the bootstrap (earliest) organization.
	backfill := []struct {
		table string
		query string
	}{
		{"gateway_keys", `SELECT organization_id::text FROM gateway_keys WHERE key_id = 'key-1'`},
		{"gateway_config", `SELECT organization_id::text FROM gateway_config`},
		{"gateway_policy_revisions", `SELECT organization_id::text FROM gateway_policy_revisions WHERE version = '1'`},
		{"gateway_traces", `SELECT organization_id::text FROM gateway_traces WHERE id = 'trace-1'`},
		{"gateway_trace_content", `SELECT organization_id::text FROM gateway_trace_content WHERE trace_id = 'trace-1'`},
		{"gateway_request_logs", `SELECT organization_id::text FROM gateway_request_logs WHERE request_id = 'req-1'`},
		{"gateway_audit", `SELECT organization_id::text FROM gateway_audit WHERE event_id = 'ev-1'`},
		{"gateway_provider_credentials", `SELECT organization_id::text FROM gateway_provider_credentials WHERE provider_id = 'openai'`},
	}
	for _, tc := range backfill {
		var org string
		if err := db.QueryRowContext(ctx, tc.query).Scan(&org); err != nil {
			t.Fatalf("%s 回填查询失败: %v", tc.table, err)
		}
		if org != testOrgA {
			t.Fatalf("%s 回填组织 = %q，期望 bootstrap 组织 %q", tc.table, org, testOrgA)
		}
	}

	indexes := []string{
		"gateway_keys_org_key_uidx",
		"gateway_config_organization_uidx",
		"gateway_policy_revisions_org_id_idx",
		"gateway_traces_org_started_idx",
		"gateway_request_logs_org_captured_idx",
		"gateway_audit_org_occurred_idx",
		"gateway_provider_credentials_org_provider_uidx",
	}
	for _, name := range indexes {
		var count int
		if err := db.QueryRowContext(ctx, `
SELECT count(*) FROM pg_indexes WHERE schemaname = $1 AND indexname = $2`,
			migrationTestSchemaName, name).Scan(&count); err != nil {
			t.Fatalf("查询索引 %s: %v", name, err)
		}
		if count != 1 {
			t.Fatalf("缺少索引 %s", name)
		}
	}

	// Each organization can own one config row and its own provider credential.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO gateway_config (organization_id, routes, providers) VALUES ($1, '[]', '[]')`, testOrgB); err != nil {
		t.Fatalf("组织 B 配置写入: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO gateway_config (organization_id, routes, providers) VALUES ($1, '[]', '[]')`, testOrgB); err == nil {
		t.Fatal("同一组织重复配置应被唯一约束拒绝")
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO gateway_provider_credentials (organization_id, provider_id, sealed) VALUES ($1, 'openai', 'sealed-b')`, testOrgB); err != nil {
		t.Fatalf("组织 B 凭证写入: %v", err)
	}
	var credentials int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM gateway_provider_credentials WHERE provider_id = 'openai'`).Scan(&credentials); err != nil {
		t.Fatalf("统计凭证: %v", err)
	}
	if credentials != 2 {
		t.Fatalf("同一 provider 跨组织凭证数 = %d，期望 2", credentials)
	}

	// Down and re-apply keep the migration usable.
	if err := goose.Down(db, dir); err != nil {
		t.Fatalf("回滚迁移 00082: %v", err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("重新执行迁移 00082: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `
SELECT count(*) FROM information_schema.columns
WHERE table_schema = $1 AND table_name = 'gateway_keys' AND column_name = 'organization_id'`,
		migrationTestSchemaName).Scan(&count); err != nil || count != 1 {
		t.Fatalf("重新升级后 organization_id 列缺失: %d, %v", count, err)
	}
	if !strings.Contains(string(raw), "IF NOT EXISTS") {
		t.Fatal("迁移文件应使用幂等语法")
	}
}

// TestGatewayRevisionVersionUniqueMigrationPG verifies 00083 renumbers
// duplicate version labels (keeping every revision row and the earliest label)
// and then enforces per-organization uniqueness.
func TestGatewayRevisionVersionUniqueMigrationPG(t *testing.T) {
	ctx := context.Background()
	const schemaName = "gwadmin_revision_migration"
	base, err := pgx.Connect(ctx, gatewayTestDSN)
	if err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	defer base.Close(ctx)
	if err := base.Ping(ctx); err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	for _, stmt := range []string{
		`DROP SCHEMA IF EXISTS ` + schemaName + ` CASCADE`,
		`CREATE SCHEMA ` + schemaName,
	} {
		if _, err := base.Exec(ctx, stmt); err != nil {
			t.Fatalf("重置迁移测试 schema: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = base.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+schemaName+` CASCADE`)
	})

	db, err := sql.Open("pgx", gatewayTestDSN+"&search_path="+schemaName)
	if err != nil {
		t.Fatalf("打开迁移测试连接: %v", err)
	}
	defer db.Close()

	// State after 00082: per-organization revisions, but the old process-local
	// counter left duplicate labels for organization A.
	for _, stmt := range []string{
		`CREATE TABLE gateway_policy_revisions (
			organization_id uuid NOT NULL,
			id         bigserial PRIMARY KEY,
			version    text NOT NULL,
			raw        bytea NOT NULL,
			signature  bytea NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now()
		)`,
		`INSERT INTO gateway_policy_revisions (organization_id, version, raw, signature) VALUES
			('` + testOrgA + `', '1', 'raw-a1', 'sig-a1'),
			('` + testOrgA + `', '2', 'raw-a2', 'sig-a2'),
			('` + testOrgA + `', '1', 'raw-a3', 'sig-a3'),
			('` + testOrgB + `', '1', 'raw-b1', 'sig-b1')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("初始化迁移前数据: %v\n%s", err, stmt)
		}
	}

	dir := t.TempDir()
	src := filepath.Join("..", "..", "..", "migrations", "00083_gateway_policy_revision_version_unique.sql")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读取迁移文件: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(src)), raw, 0o644); err != nil {
		t.Fatalf("复制迁移文件: %v", err)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("设置 goose dialect: %v", err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("执行迁移 00083: %v", err)
	}

	var indexCount int
	if err := db.QueryRowContext(ctx, `
SELECT count(*) FROM pg_indexes WHERE schemaname = $1 AND indexname = 'gateway_policy_revisions_org_version_uidx'`,
		schemaName).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("唯一索引缺失: count=%d err=%v", indexCount, err)
	}

	var total int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM gateway_policy_revisions`).Scan(&total); err != nil || total != 4 {
		t.Fatalf("迁移不应删除 revision 行: total=%d err=%v", total, err)
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, version FROM gateway_policy_revisions WHERE organization_id = $1 ORDER BY id`, testOrgA)
	if err != nil {
		t.Fatalf("查询组织 A revisions: %v", err)
	}
	defer rows.Close()
	var versions []string
	for rows.Next() {
		var id int
		var version string
		if err := rows.Scan(&id, &version); err != nil {
			t.Fatalf("扫描 revision: %v", err)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 revisions: %v", err)
	}
	// The earliest duplicate keeps its original label; later duplicates are
	// renumbered above the organization's previous maximum (2).
	if !reflect.DeepEqual(versions, []string{"1", "2", "3"}) {
		t.Fatalf("组织 A version 去重结果 = %v，期望 [1 2 3]", versions)
	}
	var orgBVersion string
	if err := db.QueryRowContext(ctx,
		`SELECT version FROM gateway_policy_revisions WHERE organization_id = $1`, testOrgB).Scan(&orgBVersion); err != nil || orgBVersion != "1" {
		t.Fatalf("组织 B version = %q, %v", orgBVersion, err)
	}

	// New duplicates are rejected by the unique index.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO gateway_policy_revisions (organization_id, version, raw, signature) VALUES ($1, '1', 'x', 'y')`,
		testOrgA); err == nil {
		t.Fatal("重复 version 应被唯一索引拒绝")
	}

	// Down and re-apply keep the migration usable.
	if err := goose.Down(db, dir); err != nil {
		t.Fatalf("回滚迁移 00083: %v", err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("重新执行迁移 00083: %v", err)
	}
	if err := db.QueryRowContext(ctx, `
SELECT count(*) FROM pg_indexes WHERE schemaname = $1 AND indexname = 'gateway_policy_revisions_org_version_uidx'`,
		schemaName).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("重新升级后唯一索引缺失: count=%d err=%v", indexCount, err)
	}
}
