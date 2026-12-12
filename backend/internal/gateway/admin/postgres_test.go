package admin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// gatewayTestDSN points at the local development test database. The password is
// a local-only development value, not a production secret.
const gatewayTestDSN = "postgres://axivow:axivow_local_dev@127.0.0.1:5432/axivow_test?sslmode=disable"

// Fixed organization IDs used by the isolated test schema. Production code
// never hard-codes organization IDs; tests need stable values for fixtures.
const (
	testOrgA = "11111111-1111-1111-1111-111111111111"
	testOrgB = "22222222-2222-2222-2222-222222222222"
)

// gatewayTestSchema uses a dedicated schema so these tests never touch the
// public schema shared by other packages. Column definitions mirror
// migrations/00045_gateway_admin.sql, 00046_gateway_trace.sql,
// 00048_gateway_config.sql, 00050_gateway_credentials.sql and
// 00082_gateway_multi_tenant.sql. The organization_id defaults keep fixtures
// written by the shared persist adapter (which may not be organization-aware
// yet) inside testOrgA.
var gatewayTestSchema = []string{
	`DROP SCHEMA IF EXISTS gwadmin CASCADE`,
	`CREATE SCHEMA gwadmin`,
	`CREATE TABLE organizations (
		id         uuid PRIMARY KEY,
		name       text NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	)`,
	`INSERT INTO organizations (id, name, created_at) VALUES
		('` + testOrgA + `', 'Org A', now() - interval '2 days'),
		('` + testOrgB + `', 'Org B', now() - interval '1 day')`,
	`CREATE TABLE gateway_keys (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		key_id         text NOT NULL,
		tenant_id      text NOT NULL,
		app_id         text NOT NULL,
		key_name       text NOT NULL DEFAULT '',
		key_group      text NOT NULL DEFAULT '',
		secret_hash    text NOT NULL,
		allowed_models jsonb NOT NULL DEFAULT '[]',
		disabled       boolean NOT NULL DEFAULT false,
		expires_at     timestamptz,
		created_at     timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (key_id),
		UNIQUE (organization_id, key_id)
	)`,
	`CREATE TABLE gateway_policy_revisions (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		id         bigserial PRIMARY KEY,
		version    text NOT NULL,
		raw        bytea NOT NULL,
		signature  bytea NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	)`,
	`CREATE UNIQUE INDEX gateway_policy_revisions_org_version_uidx
		ON gateway_policy_revisions (organization_id, version)`,
	`CREATE TABLE gateway_audit (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		event_id    text PRIMARY KEY,
		occurred_at timestamptz NOT NULL DEFAULT now(),
		decision    text NOT NULL,
		payload     jsonb NOT NULL
	)`,
	`CREATE TABLE gateway_provider_credentials (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		provider_id text NOT NULL,
		sealed      bytea NOT NULL,
		updated_at  timestamptz NOT NULL DEFAULT now(),
		UNIQUE (organization_id, provider_id)
	)`,
	`CREATE TABLE gateway_config (
		id              smallint DEFAULT 1,
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		routes          jsonb NOT NULL DEFAULT '[]'::jsonb,
		providers       jsonb NOT NULL DEFAULT '[]'::jsonb,
		updated_at      timestamptz NOT NULL DEFAULT now(),
		UNIQUE (organization_id)
	)`,
	`INSERT INTO gateway_config (id) VALUES (1) ON CONFLICT DO NOTHING`,
	// Production partitions gateway_traces; the aggregate SQL only needs the
	// same columns and primary key.
	`CREATE TABLE gateway_traces (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		id            text NOT NULL,
		session_id    text NOT NULL DEFAULT '',
		app_id        text NOT NULL DEFAULT '',
		key_id        text NOT NULL DEFAULT '',
		provider      text NOT NULL DEFAULT '',
		route_id      text NOT NULL DEFAULT '',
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
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		trace_id   text NOT NULL,
		created_at timestamptz NOT NULL,
		content    bytea NOT NULL,
		PRIMARY KEY (trace_id, created_at)
	)`,
	`CREATE TABLE gateway_heartbeats (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		instance_id text NOT NULL,
		version     text NOT NULL DEFAULT '',
		started_at  timestamptz NOT NULL,
		reported_at timestamptz NOT NULL,
		PRIMARY KEY (organization_id, instance_id)
	)`,
	`CREATE TABLE gateway_request_logs (
		organization_id uuid NOT NULL DEFAULT '` + testOrgA + `',
		request_id  text PRIMARY KEY,
		captured_at timestamptz NOT NULL DEFAULT now(),
		content     bytea NOT NULL
	)`,
}

// newGatewayTestPool returns a pool bound to the isolated gwadmin schema. If
// PostgreSQL is unavailable the test is skipped rather than failed.
func newGatewayTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(gatewayTestDSN)
	if err != nil {
		t.Fatalf("解析测试库 DSN: %v", err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET search_path TO gwadmin, public`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	t.Cleanup(pool.Close)
	for _, stmt := range gatewayTestSchema {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("初始化 gwadmin schema: %v", err)
		}
	}
	return pool
}

func newGatewayTestStore(t *testing.T) (*Store, *PG, *pgxpool.Pool) {
	t.Helper()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)
	s := New([]byte("server-secret"))
	s.SetPG(pg)
	s.SetOrganizationID(testOrgA)
	return s, pg, pool
}

// bindOrganization forwards testOrgA to adapters that support organization
// scoping, so tests writing through shared adapters directly stay in one
// organization regardless of adapter progress.
func bindOrganization(t *testing.T, v any) {
	t.Helper()
	if scoped, ok := v.(OrganizationScoped); ok {
		scoped.SetOrganizationID(testOrgA)
	}
}

func TestPGSaveAndListKeys(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)

	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	// Inserted out of order on purpose; ListKeys must order by key_id.
	keys := []policy.Key{
		{KeyID: "k2", TenantID: "org", AppID: "app-b", SecretHash: "hash-2", AllowedModels: []string{"gpt-5", "claude"}, Disabled: true, ExpiresAt: expires},
		{KeyID: "k1", TenantID: "org", AppID: "app-a", SecretHash: "hash-1"},
	}
	for _, k := range keys {
		if err := pg.SaveKey(ctx, k); err != nil {
			t.Fatalf("SaveKey(%s): %v", k.KeyID, err)
		}
	}

	got, err := pg.ListKeys(ctx)
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListKeys 返回 %d 条，期望 2", len(got))
	}
	if got[0].KeyID != "k1" || got[1].KeyID != "k2" {
		t.Fatalf("ListKeys 排序错误: %s, %s", got[0].KeyID, got[1].KeyID)
	}
	if got[0].TenantID != "org" || got[0].AppID != "app-a" || got[0].SecretHash != "hash-1" {
		t.Fatalf("k1 字段错误: %+v", got[0])
	}
	if !got[0].ExpiresAt.IsZero() {
		t.Fatalf("k1 expires_at 应为空，得到 %v", got[0].ExpiresAt)
	}
	if !got[1].Disabled {
		t.Fatal("k2 disabled 应为 true")
	}
	if !reflect.DeepEqual(got[1].AllowedModels, []string{"gpt-5", "claude"}) {
		t.Fatalf("k2 allowed_models = %v", got[1].AllowedModels)
	}
	if !got[1].ExpiresAt.Equal(expires) {
		t.Fatalf("k2 expires_at = %v，期望 %v", got[1].ExpiresAt, expires)
	}

	// Re-saving updates disabled/allowed_models/expires_at.
	updated := policy.Key{KeyID: "k1", TenantID: "org", AppID: "app-a", SecretHash: "hash-1", AllowedModels: []string{"gpt-6"}, Disabled: true}
	if err := pg.SaveKey(ctx, updated); err != nil {
		t.Fatalf("SaveKey 更新: %v", err)
	}
	got, err = pg.ListKeys(ctx)
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	k1 := got[0]
	if !k1.Disabled || !reflect.DeepEqual(k1.AllowedModels, []string{"gpt-6"}) || !k1.ExpiresAt.IsZero() {
		t.Fatalf("k1 更新后 = %+v", k1)
	}
}

func TestPGListKeysPage(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)

	now := time.Now().UTC()
	keys := []policy.Key{
		{KeyID: "k1", TenantID: "org", AppID: "app-alpha", Name: "Alpha", Group: "group-a", SecretHash: "h1"},
		{KeyID: "k2", TenantID: "org", AppID: "app-beta", Name: "Beta", Group: "group-b", SecretHash: "h2"},
		{KeyID: "k3", TenantID: "org", AppID: "app-gamma", Name: "Gamma", Group: "group-b", SecretHash: "h3", Disabled: true},
		{KeyID: "k4", TenantID: "org", AppID: "app-delta", Name: "Delta", Group: "group-a", SecretHash: "h4", ExpiresAt: now.Add(-time.Hour)},
		{KeyID: "k5", TenantID: "org", AppID: "app-epsilon", Name: "Prod Key", Group: "group-b", SecretHash: "h5", ExpiresAt: now.Add(time.Hour)},
	}
	for _, k := range keys {
		if err := pg.SaveKey(ctx, k); err != nil {
			t.Fatalf("SaveKey(%s): %v", k.KeyID, err)
		}
	}

	check := func(t *testing.T, name string, f KeyListFilter, page, pageSize int, wantIDs []string, wantTotal int) {
		t.Helper()
		got, total, err := pg.ListKeysPage(ctx, f, page, pageSize)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if total != wantTotal {
			t.Fatalf("%s: total = %d，期望 %d", name, total, wantTotal)
		}
		gotIDs := make([]string, 0, len(got))
		for _, k := range got {
			gotIDs = append(gotIDs, k.KeyID)
		}
		if !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("%s: key_id = %v，期望 %v", name, gotIDs, wantIDs)
		}
	}

	check(t, "全部默认页", KeyListFilter{}, 1, defaultKeyPageSize, []string{"k1", "k2", "k3", "k4", "k5"}, 5)
	check(t, "第 2 页", KeyListFilter{}, 2, 2, []string{"k3", "k4"}, 5)
	check(t, "第 3 页", KeyListFilter{}, 3, 2, []string{"k5"}, 5)
	check(t, "超出范围页", KeyListFilter{}, 9, 2, []string{}, 5)
	check(t, "按名称搜索", KeyListFilter{Query: "prod"}, 1, 20, []string{"k5"}, 1)
	check(t, "按 app_id 搜索忽略大小写", KeyListFilter{Query: "APP-BETA"}, 1, 20, []string{"k2"}, 1)
	check(t, "按分组筛选", KeyListFilter{Group: "group-b"}, 1, 20, []string{"k2", "k3", "k5"}, 3)
	check(t, "启用状态", KeyListFilter{Status: "enabled"}, 1, 20, []string{"k1", "k2", "k5"}, 3)
	check(t, "禁用状态", KeyListFilter{Status: "disabled"}, 1, 20, []string{"k3"}, 1)
	check(t, "过期状态", KeyListFilter{Status: "expired"}, 1, 20, []string{"k4"}, 1)
	check(t, "分组与状态组合", KeyListFilter{Group: "group-b", Status: "enabled"}, 1, 20, []string{"k2", "k5"}, 2)
	check(t, "无匹配", KeyListFilter{Query: "zzz"}, 1, 20, []string{}, 0)

	// pageSize is normalized defensively even when the handler passed an
	// out-of-range value.
	got, total, err := pg.ListKeysPage(ctx, KeyListFilter{}, 1, 1000)
	if err != nil || total != 5 || len(got) != 5 {
		t.Fatalf("超大 page_size 归一化后 = %d 条（total %d）, %v", len(got), total, err)
	}
	if _, _, err := (&PG{}).ListKeysPage(ctx, KeyListFilter{}, 1, 20); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("未设置组织时错误 = %v，期望 ErrOrganizationNotSet", err)
	}
}

func TestPGRevisionLatest(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)

	if _, err := pg.LatestRevision(ctx); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("空表 LatestRevision 错误 = %v，期望 pgx.ErrNoRows", err)
	}

	rev1 := Revision{Version: "1", Raw: []byte(`version: "1"`), Signature: []byte{1, 2, 3}}
	rev2 := Revision{Version: "2", Raw: []byte(`version: "2"`), Signature: []byte{4, 5, 6}}
	if err := pg.SaveRevision(ctx, rev1); err != nil {
		t.Fatalf("SaveRevision(1): %v", err)
	}
	if err := pg.SaveRevision(ctx, rev2); err != nil {
		t.Fatalf("SaveRevision(2): %v", err)
	}

	latest, err := pg.LatestRevision(ctx)
	if err != nil {
		t.Fatalf("LatestRevision: %v", err)
	}
	if latest.Version != "2" || string(latest.Raw) != `version: "2"` || !reflect.DeepEqual(latest.Signature, rev2.Signature) {
		t.Fatalf("LatestRevision = %+v", latest)
	}
	if latest.ID != 2 {
		t.Fatalf("LatestRevision.ID = %d，期望 2", latest.ID)
	}
	if latest.CreatedAt.IsZero() {
		t.Fatal("LatestRevision.CreatedAt 应来自数据库默认值")
	}
}

func TestPGCredentialUpsert(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)

	if _, err := pg.GetCredential(ctx, "openai"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("缺失凭证错误 = %v，期望 pgx.ErrNoRows", err)
	}
	if err := pg.SaveCredential(ctx, "openai", []byte("sealed-1")); err != nil {
		t.Fatalf("SaveCredential: %v", err)
	}
	got, err := pg.GetCredential(ctx, "openai")
	if err != nil || string(got) != "sealed-1" {
		t.Fatalf("GetCredential = %q, %v", got, err)
	}
	if err := pg.SaveCredential(ctx, "openai", []byte("sealed-2")); err != nil {
		t.Fatalf("SaveCredential 更新: %v", err)
	}
	got, err = pg.GetCredential(ctx, "openai")
	if err != nil || string(got) != "sealed-2" {
		t.Fatalf("GetCredential 更新后 = %q, %v", got, err)
	}
}

func TestPGRecordAndQueryAudit(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)

	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	events := []audit.Event{
		{EventID: "ev-1", OccurredAt: base, Decision: "allow", TenantID: "org", AppID: "app-a"},
		{EventID: "ev-2", OccurredAt: base.Add(time.Minute), Decision: "block", AppID: "app-b", MatchedRuleIDs: []string{"r1"}},
		{EventID: "ev-3", OccurredAt: base.Add(2 * time.Minute), Decision: "block", HTTPStatus: 403},
		{EventID: "ev-4", OccurredAt: base.Add(3 * time.Minute), Decision: "redact", Stream: true},
		{EventID: "ev-5", OccurredAt: base.Add(4 * time.Minute), Decision: "block", AppID: "app-c",
			Findings: []audit.FindingSummary{{RuleID: "r9", Detector: "pii.phone", Action: "block", Count: 2}}},
	}
	for _, ev := range events {
		if err := pg.RecordAudit(ctx, ev); err != nil {
			t.Fatalf("RecordAudit(%s): %v", ev.EventID, err)
		}
	}

	all, err := pg.QueryAudit(ctx, "", time.Time{}, time.Time{}, 10, 0)
	if err != nil {
		t.Fatalf("QueryAudit: %v", err)
	}
	if len(all) != 5 || all[0].EventID != "ev-5" || all[4].EventID != "ev-1" {
		t.Fatalf("QueryAudit 顺序错误: %+v", eventIDs(all))
	}
	// Payload must round-trip through jsonb.
	if all[0].AppID != "app-c" || len(all[0].Findings) != 1 || all[0].Findings[0].RuleID != "r9" || all[0].Findings[0].Count != 2 {
		t.Fatalf("payload 反序列化错误: %+v", all[0])
	}
	if !all[0].OccurredAt.Equal(events[4].OccurredAt) {
		t.Fatalf("occurred_at = %v，期望 %v", all[0].OccurredAt, events[4].OccurredAt)
	}
	if all[1].EventID != "ev-4" || !all[1].Stream {
		t.Fatalf("ev-4 = %+v", all[1])
	}

	blocked, err := pg.QueryAudit(ctx, "block", time.Time{}, time.Time{}, 10, 0)
	if err != nil {
		t.Fatalf("QueryAudit(block): %v", err)
	}
	if got := eventIDs(blocked); !reflect.DeepEqual(got, []string{"ev-5", "ev-3", "ev-2"}) {
		t.Fatalf("decision 过滤 = %v", got)
	}
	if blocked[0].MatchedRuleIDs == nil && blocked[2].MatchedRuleIDs == nil {
		t.Fatal("expected matched_rule_ids round-trip on ev-2")
	}
	if !reflect.DeepEqual(blocked[2].MatchedRuleIDs, []string{"r1"}) {
		t.Fatalf("ev-2 matched_rule_ids = %v", blocked[2].MatchedRuleIDs)
	}

	windowed, err := pg.QueryAudit(ctx, "", base.Add(time.Minute), base.Add(3*time.Minute), 10, 0)
	if err != nil {
		t.Fatalf("QueryAudit(from,to): %v", err)
	}
	if got := eventIDs(windowed); !reflect.DeepEqual(got, []string{"ev-4", "ev-3", "ev-2"}) {
		t.Fatalf("from/to 过滤 = %v", got)
	}

	page1, err := pg.QueryAudit(ctx, "", time.Time{}, time.Time{}, 2, 0)
	if err != nil {
		t.Fatalf("QueryAudit(limit): %v", err)
	}
	if got := eventIDs(page1); !reflect.DeepEqual(got, []string{"ev-5", "ev-4"}) {
		t.Fatalf("limit=2 = %v", got)
	}
	page2, err := pg.QueryAudit(ctx, "", time.Time{}, time.Time{}, 2, 2)
	if err != nil {
		t.Fatalf("QueryAudit(offset): %v", err)
	}
	if got := eventIDs(page2); !reflect.DeepEqual(got, []string{"ev-3", "ev-2"}) {
		t.Fatalf("limit=2 offset=2 = %v", got)
	}
	// Negative offset is clamped to zero.
	negOffset, err := pg.QueryAudit(ctx, "", time.Time{}, time.Time{}, 5, -3)
	if err != nil || len(negOffset) != 5 {
		t.Fatalf("负 offset = %d 条, %v", len(negOffset), err)
	}
	// Oversized limit falls back to the default cap but still returns rows.
	capped, err := pg.QueryAudit(ctx, "", time.Time{}, time.Time{}, 500, 0)
	if err != nil || len(capped) != 5 {
		t.Fatalf("limit=500 = %d 条, %v", len(capped), err)
	}

	// Duplicate event_id must not overwrite the original payload.
	dup := events[1]
	dup.Decision = "allow"
	if err := pg.RecordAudit(ctx, dup); err != nil {
		t.Fatalf("RecordAudit 重复: %v", err)
	}
	blocked, err = pg.QueryAudit(ctx, "block", time.Time{}, time.Time{}, 10, 0)
	if err != nil || len(blocked) != 3 {
		t.Fatalf("冲突后 block = %d 条, %v", len(blocked), err)
	}
	allowed, err := pg.QueryAudit(ctx, "allow", time.Time{}, time.Time{}, 10, 0)
	if err != nil || len(allowed) != 1 || allowed[0].EventID != "ev-1" {
		t.Fatalf("冲突后 allow = %v, %v", eventIDs(allowed), err)
	}
}

func eventIDs(events []audit.Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = ev.EventID
	}
	return out
}

func TestPGUsageAndConfig(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)
	pg.SetOrganizationID(testOrgA)
	tr := persist.NewTraces(pool)
	bindOrganization(t, tr)

	now := time.Now().UTC().Truncate(time.Second)
	writes := []trace.Trace{
		{ID: "t1", AppID: "app-a", Model: "gpt-5", Status: "allow", StartedAt: now.Add(-10 * time.Minute), TTFTMS: 100, InputTokens: 10, OutputTokens: 5},
		{ID: "t2", AppID: "app-b", Model: "gpt-5", Status: "blocked", StartedAt: now.Add(-5 * time.Minute), TTFTMS: 300, InputTokens: 20},
		{ID: "t3", AppID: "app-a", Model: "gpt-5", Status: "allow", StartedAt: now.Add(-48 * time.Hour), TTFTMS: 900, InputTokens: 1000},
	}
	for _, w := range writes {
		if err := tr.Write(ctx, w); err != nil {
			t.Fatalf("写入 trace %s: %v", w.ID, err)
		}
	}

	u, err := pg.Usage(ctx, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	want := Usage{Requests: 2, Tokens: 35, TTFTMS: 200, Blocked: 1}
	if u != want {
		t.Fatalf("Usage = %+v，期望 %+v", u, want)
	}

	routes := []routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Protocol: "openai", Provider: "openai"}}
	providers := []policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}}
	if err := pg.SaveConfig(ctx, routes, providers); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	gotRoutes, gotProviders, err := pg.LoadConfig(ctx)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !reflect.DeepEqual(gotRoutes, routes) || !reflect.DeepEqual(gotProviders, providers) {
		t.Fatalf("LoadConfig = %+v / %+v", gotRoutes, gotProviders)
	}

	// A second save replaces the document.
	routes2 := []routing.Route{{Hosts: []string{"api.anthropic.com"}, Paths: []string{"/v1/messages"}, Protocol: "anthropic", Provider: "anthropic"}}
	if err := pg.SaveConfig(ctx, routes2, nil); err != nil {
		t.Fatalf("SaveConfig 更新: %v", err)
	}
	gotRoutes, gotProviders, err = pg.LoadConfig(ctx)
	if err != nil || !reflect.DeepEqual(gotRoutes, routes2) {
		t.Fatalf("LoadConfig 更新后 = %+v, %v", gotRoutes, err)
	}
	if len(gotProviders) != 0 {
		t.Fatalf("providers 应为空，得到 %+v", gotProviders)
	}

	// Missing config row is not an error.
	if _, err := pool.Exec(ctx, `DELETE FROM gateway_config`); err != nil {
		t.Fatalf("删除 config: %v", err)
	}
	gotRoutes, gotProviders, err = pg.LoadConfig(ctx)
	if err != nil || gotRoutes != nil || gotProviders != nil {
		t.Fatalf("缺失 config = %+v / %+v, %v", gotRoutes, gotProviders, err)
	}
}

func TestStorePGKeysAfterRestart(t *testing.T) {
	ctx := context.Background()
	s1, pg, _ := newGatewayTestStore(t)
	h1 := s1.Handler(testEdSigner(t))

	rec := gatewayRequest(t, h1, http.MethodPost, "/api/v1/gateway/keys",
		`{"tenant_id":"org-1","app_id":"app-1","models":["gpt-5"],"ttl_seconds":3600}`, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建 key = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Key    policy.Key `json:"key"`
		Secret string     `json:"secret"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析创建响应: %v", err)
	}
	if created.Key.KeyID == "" || created.Key.TenantID != "org-1" || created.Key.AppID != "app-1" {
		t.Fatalf("创建响应 = %+v", created)
	}
	if created.Key.ExpiresAt.IsZero() {
		t.Fatal("ttl_seconds 应写入 expires_at")
	}
	if created.Secret == "" {
		t.Fatal("创建响应应包含一次性 secret")
	}

	dbKeys, err := pg.ListKeys(ctx)
	if err != nil || len(dbKeys) != 1 || dbKeys[0].KeyID != created.Key.KeyID {
		t.Fatalf("PG 中 key = %+v, %v", dbKeys, err)
	}
	// created.Key came from JSON where secret_hash is hidden (json:"-"); the
	// persisted row must still carry the HMAC hash.
	if len(dbKeys[0].SecretHash) != 64 || dbKeys[0].SecretHash == "" {
		t.Fatalf("PG 中 secret_hash 未持久化: %q", dbKeys[0].SecretHash)
	}

	// Restart equivalent: a fresh Store hydrates keys from PostgreSQL.
	s2 := New([]byte("server-secret"))
	s2.SetPG(pg)
	s2.SetOrganizationID(testOrgA)
	if err := s2.LoadKeys(ctx); err != nil {
		t.Fatalf("LoadKeys: %v", err)
	}
	h2 := s2.Handler(edSigner{})
	rec = gatewayRequest(t, h2, http.MethodGet, "/api/v1/gateway/keys", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("重启后 GET keys = %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Items []policy.Key `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("解析 keys 响应: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].KeyID != created.Key.KeyID {
		t.Fatalf("重启后 keys = %+v", listed.Items)
	}

	// Published bundles are built from the hydrated in-memory key map.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rev, err := s2.Publish(edSigner{priv}, time.Hour)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := policy.Verify(rev.Raw, rev.Signature, pub); err != nil {
		t.Fatalf("bundle 签名: %v", err)
	}
	bundle, err := policy.Parse(rev.Raw)
	if err != nil {
		t.Fatalf("解析 bundle: %v", err)
	}
	if len(bundle.Keys) != 1 || bundle.Keys[0].KeyID != created.Key.KeyID {
		t.Fatalf("bundle 未包含 LoadKeys 加载的 key: %+v", bundle.Keys)
	}
}

func TestStorePGPublishPersistsAndServesBundles(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	s.SetControlToken([]byte("ctl-token"))
	if err := s.SetConfig(
		[]routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Protocol: "openai", Provider: "openai"}},
		[]policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}},
		nil, nil,
	); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	h := s.Handler(edSigner{priv})

	// No revision yet: the PG branch reports 404 instead of an empty bundle.
	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "ctl-token")
	if rec.Code != http.StatusNotFound || !jsonContains(rec, "no_bundle") {
		t.Fatalf("无 revision 时 bundles = %d %s", rec.Code, rec.Body.String())
	}

	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body.String())
	}
	var published struct {
		Revision  int    `json:"revision"`
		Version   string `json:"version"`
		Signature []byte `json:"signature"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &published); err != nil {
		t.Fatalf("解析 publish 响应: %v", err)
	}
	if published.Version != "1" {
		t.Fatalf("首次 publish version = %q", published.Version)
	}

	latest, err := pg.LatestRevision(ctx)
	if err != nil {
		t.Fatalf("LatestRevision: %v", err)
	}
	if latest.Version != "1" {
		t.Fatalf("持久化 revision version = %q", latest.Version)
	}
	if err := policy.Verify(latest.Raw, latest.Signature, pub); err != nil {
		t.Fatalf("持久化 revision 签名: %v", err)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "ctl-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET bundles = %d %s", rec.Code, rec.Body.String())
	}
	etag1 := bundleETag(latest.Raw)
	if got := rec.Header().Get("ETag"); got != etag1 {
		t.Fatalf("ETag = %q，期望内容哈希 %q", got, etag1)
	}
	if err := policy.Verify(rec.Body.Bytes(), latest.Signature, pub); err != nil {
		t.Fatalf("响应 bundle 签名: %v", err)
	}
	bundle, err := policy.Parse(rec.Body.Bytes())
	if err != nil || bundle.Version != "1" {
		t.Fatalf("响应 bundle = %+v, %v", bundle, err)
	}

	// Second publish becomes the latest revision served from PostgreSQL.
	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("第二次 publish = %d %s", rec.Code, rec.Body.String())
	}
	latest, err = pg.LatestRevision(ctx)
	if err != nil || latest.Version != "2" || latest.ID != 2 {
		t.Fatalf("第二次 LatestRevision = %+v, %v", latest, err)
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "ctl-token")
	etag2 := bundleETag(latest.Raw)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != etag2 {
		t.Fatalf("第二次 GET bundles = %d ETag=%q，期望 %q", rec.Code, rec.Header().Get("ETag"), etag2)
	}
	if etag1 == etag2 {
		t.Fatal("内容变化后 ETag 不应保持不变")
	}
	bundle, err = policy.Parse(rec.Body.Bytes())
	if err != nil || bundle.Version != "2" {
		t.Fatalf("第二次 bundle = %+v, %v", bundle, err)
	}

	// Conditional requests: the current ETag yields 304, the old ETag does not.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateway/bundles", nil)
	req.Header.Set("Authorization", "Bearer ctl-token")
	req.Header.Set("If-None-Match", etag2)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("当前 If-None-Match = %d", rec2.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/gateway/bundles", nil)
	req.Header.Set("Authorization", "Bearer ctl-token")
	req.Header.Set("If-None-Match", etag1)
	rec2 = httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("旧 If-None-Match = %d，期望 200", rec2.Code)
	}
}

// gatewayRequest issues a control-plane request, optionally with a bearer
// service token, and returns the recorded response.
func gatewayRequest(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func jsonContains(rec *httptest.ResponseRecorder, want string) bool {
	return strings.Contains(rec.Body.String(), want)
}
