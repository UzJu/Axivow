package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// 00085 迁移：合法旧 ttl_seconds 按 created_at 回填/收紧 expires_at；不从迁移
// 执行时刻重新计时，也不延长更早的到期。非法旧值保持原样（授权层拒绝使用）。
// 本测试与其它 PostgreSQL 集成测试一样需要本地测试库 axivow_test。

func migrationUpSQL(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取迁移文件: %v", err)
	}
	text := string(data)
	upStart := strings.Index(text, "-- +goose Up")
	if upStart < 0 {
		t.Fatal("迁移文件缺少 Up 段")
	}
	downStart := strings.Index(text, "-- +goose Down")
	if downStart < 0 {
		downStart = len(text)
	}
	up := text[upStart:downStart]
	var builder strings.Builder
	for _, line := range strings.Split(up, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		builder.WriteString(line)
		builder.WriteString("\n")
	}
	return builder.String()
}

func TestToolGrantTTLMigrationBackfill(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, toolGrantTestOrg, "org-tool-grant-ttl", "admin")

	pool, err := pgxpool.New(ctx, testDSN())
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	t.Cleanup(pool.Close)

	// PostgreSQL timestamptz 只保留微秒；构造期望值时必须先截断，否则 ns 余数会造成 flaky 相等比较。
	createdLongAgo := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Microsecond)
	laterExpiry := createdLongAgo.Add(72 * time.Hour)
	earlierExpiry := createdLongAgo.Add(10 * time.Minute)

	insert := func(toolPattern string, constraints string, expires any) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
INSERT INTO tool_grants (organization_id, principal_type, principal_id, product, tool_pattern,
  allowed_actions, effect, resource_scope, constraints, source, created_at, expires_at)
VALUES ($1, 'agent', $2, 'claude-code', $3, ARRAY['execute'], 'allow', '{}'::jsonb, $4::jsonb, 'policy', $5, $6)`,
			toolGrantTestOrg, toolGrantTestAgent, toolPattern, constraints, createdLongAgo, expires); err != nil {
			t.Fatalf("插入历史 grant: %v", err)
		}
	}

	// 1) TTL 且无到期：应回填 created_at + TTL。
	insert("mcp__ttl__none", `{"ttl_seconds":3600}`, nil)
	// 2) TTL 但到期更晚：应收紧到 created_at + TTL。
	insert("mcp__ttl__later", `{"ttl_seconds":3600}`, laterExpiry)
	// 3) TTL 但到期更早：不得延长。
	insert("mcp__ttl__earlier", `{"ttl_seconds":3600}`, earlierExpiry)
	// 4) 非法 TTL：保持原样，由授权层拒绝。
	insert("mcp__ttl__invalid", `{"ttl_seconds":-5}`, nil)
	// 5) 无 TTL 且无到期：保持永久。
	insert("mcp__ttl__permanent", `{}`, nil)

	if _, err := pool.Exec(ctx, migrationUpSQL(t, "../../../migrations/00085_tool_grant_ttl.sql")); err != nil {
		t.Fatalf("执行迁移: %v", err)
	}

	type row struct {
		expires *time.Time
	}
	read := func(pattern string) *time.Time {
		t.Helper()
		var got *time.Time
		if err := pool.QueryRow(ctx,
			`SELECT expires_at FROM tool_grants WHERE organization_id = $1 AND tool_pattern = $2`,
			toolGrantTestOrg, pattern).Scan(&got); err != nil {
			t.Fatalf("读取 %s: %v", pattern, err)
		}
		return got
	}

	want := createdLongAgo.Add(time.Hour)
	none := read("mcp__ttl__none")
	if none == nil || !none.Equal(want) {
		t.Fatalf("TTL 无到期回填 = %v，期望 %v", none, want)
	}
	later := read("mcp__ttl__later")
	if later == nil || !later.Equal(want) {
		t.Fatalf("更晚到期应收紧到 %v，实际 %v", want, later)
	}
	earlier := read("mcp__ttl__earlier")
	if earlier == nil || !earlier.Equal(earlierExpiry) {
		t.Fatalf("更早到期不得延长: 实际 %v，期望 %v", earlier, earlierExpiry)
	}
	if invalid := read("mcp__ttl__invalid"); invalid != nil {
		t.Fatalf("非法旧 TTL 不得变成受限或无限到期: %v", invalid)
	}
	if permanent := read("mcp__ttl__permanent"); permanent != nil {
		t.Fatalf("无 TTL 记录应保持永久: %v", permanent)
	}
}
