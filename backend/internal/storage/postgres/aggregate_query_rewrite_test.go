package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// seedAggregateSkill 创建组织内的 skill 资产与版本，供聚合重写测试使用。
func seedAggregateSkill(t *testing.T, store *Store, ctx context.Context, orgID, name, hash string) (assetID, versionID string) {
	t.Helper()
	if err := store.pool.QueryRow(ctx, `
INSERT INTO assets (organization_id, asset_type, name) VALUES ($1, 'skill', $2) RETURNING id`,
		orgID, name).Scan(&assetID); err != nil {
		t.Fatalf("插入 skill 资产: %v", err)
	}
	if err := store.pool.QueryRow(ctx, `
INSERT INTO asset_versions (organization_id, asset_id, version, content_hash) VALUES ($1, $2, 'v1', $3) RETURNING id`,
		orgID, assetID, hash).Scan(&versionID); err != nil {
		t.Fatalf("插入 skill 版本: %v", err)
	}
	return assetID, versionID
}

func seedAggregateEndpoint(t *testing.T, store *Store, ctx context.Context, orgID, hostname string) inventory.Endpoint {
	t.Helper()
	ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: hostname, OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(%s): %v", hostname, err)
	}
	return ep
}

// 合并后的单个 run 聚合必须保持观测计数/最近观测与分类 top-3、严重度计数语义。
func TestSkillTaskAggregateMergesObservationsAndFindings(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000031"
	bootstrapOrg(ctx, t, store, orgID, "task-aggregate", "admin")

	assetID, versionID := seedAggregateSkill(t, store, ctx, orgID, "skill:aggregate", "aggregate-content")
	epOld := seedAggregateEndpoint(t, store, ctx, orgID, "task-agg-old")
	epNew := seedAggregateEndpoint(t, store, ctx, orgID, "task-agg-new")

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	insertObs := func(endpointID, product, scope, key, path string, seen time.Time) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, asset_id, asset_version_id, source_scope, source_key,
   source_path, agent_product, state, permission_state, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'observed', 'observed', $9)`,
			orgID, endpointID, assetID, versionID, scope, key, path, product, seen); err != nil {
			t.Fatalf("插入观测: %v", err)
		}
	}
	insertObs(epOld.ID, "claude-code", "skills", "aggregate-old", "/skills/old", base)
	insertObs(epNew.ID, "codex", "skills", "aggregate-new", "/skills/new", base.Add(time.Hour))
	// 同一端点的第二条观测只增加行数，不增加不同端点数。
	insertObs(epOld.ID, "claude-code", "skills", "aggregate-old-second", "/skills/old/second", base.Add(-time.Hour))

	run, err := store.CreateRun(ctx, orgID, versionID, "request-aggregate", []string{"static"})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	findings := []struct {
		category string
		severity string
		n        int
	}{
		{"dangerous.shell", "high", 2},
		{"credential.access", "critical", 1},
		{"instruction.override", "medium", 3},
		{"network.exfil", "low", 1},
		{"encoding.hidden", "info", 1},
	}
	for _, f := range findings {
		for i := 0; i < f.n; i++ {
			if _, err := store.pool.Exec(ctx, `
INSERT INTO findings
  (organization_id, assessment_run_id, asset_id, asset_version_id, content_hash,
   category, severity, detector)
VALUES ($1, $2, $3, $4, 'aggregate-content', $5, $6, 'static')`,
				orgID, run.ID, assetID, versionID, f.category, f.severity); err != nil {
				t.Fatalf("插入 finding: %v", err)
			}
		}
	}

	task, err := store.GetSkillTask(ctx, orgID, run.ID)
	if err != nil {
		t.Fatalf("GetSkillTask: %v", err)
	}
	if task.ObservationCount != 2 {
		t.Fatalf("observation_count = %d，期望 2", task.ObservationCount)
	}
	if task.EndpointID != epNew.ID || task.AgentProduct != "codex" || task.SourcePath != "/skills/new" {
		t.Fatalf("最近观测 = %s/%s/%s，期望新的 codex 观测", task.EndpointID, task.AgentProduct, task.SourcePath)
	}
	wantRisks := struct{ critical, high, medium, low, info int }{1, 2, 3, 1, 1}
	if task.Risks.Critical != wantRisks.critical || task.Risks.High != wantRisks.high ||
		task.Risks.Medium != wantRisks.medium || task.Risks.Low != wantRisks.low ||
		task.Risks.Info != wantRisks.info {
		t.Fatalf("风险计数 = %+v", task.Risks)
	}
	if len(task.TopRisks) != 3 {
		t.Fatalf("top_risks 数 = %d，期望 3: %+v", len(task.TopRisks), task.TopRisks)
	}
	wantTop := []struct {
		category string
		severity string
		count    int
	}{
		{"credential.access", "critical", 1},
		{"dangerous.shell", "high", 2},
		{"instruction.override", "medium", 3},
	}
	for i, want := range wantTop {
		got := task.TopRisks[i]
		if got.Category != want.category || string(got.Severity) != want.severity || got.Count != want.count {
			t.Fatalf("top_risks[%d] = %+v，期望 %+v", i, got, want)
		}
	}

	page, err := store.ListSkillTasks(ctx, orgID, assessment.TaskFilter{Limit: 20})
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("ListSkillTasks = %+v %v", page, err)
	}
	if page.Items[0].ObservationCount != 2 || len(page.Items[0].TopRisks) != 3 {
		t.Fatalf("列表聚合 = %+v", page.Items[0])
	}
}

// 一次 GROUPING SETS 扫描必须给出与原两条查询相同的汇总与产品分布。
func TestMCPSummaryGroupsObservedServerUsage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-000000000041"
	orgB := "00000000-0000-4000-8000-000000000042"
	orgEmpty := "00000000-0000-4000-8000-000000000043"
	bootstrapOrg(ctx, t, store, orgA, "mcp-summary-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "mcp-summary-b", "admin-b")
	bootstrapOrg(ctx, t, store, orgEmpty, "mcp-summary-empty", "admin-e")

	epA1 := seedAggregateEndpoint(t, store, ctx, orgA, "mcp-summary-a1")
	epA2 := seedAggregateEndpoint(t, store, ctx, orgA, "mcp-summary-a2")
	epB := seedAggregateEndpoint(t, store, ctx, orgB, "mcp-summary-b1")

	insertAsset := func(orgID, name string, assetType inventory.AssetType) string {
		t.Helper()
		var id string
		if err := store.pool.QueryRow(ctx, `
INSERT INTO assets (organization_id, asset_type, name) VALUES ($1, $2, $3) RETURNING id`,
			orgID, assetType, name).Scan(&id); err != nil {
			t.Fatalf("插入资产 %s: %v", name, err)
		}
		return id
	}
	server1 := insertAsset(orgA, "filesystem", inventory.AssetTypeMCPServer)
	server2 := insertAsset(orgA, "github", inventory.AssetTypeMCPServer)
	tool1 := insertAsset(orgA, "filesystem/read_file", inventory.AssetTypeMCPTool)
	serverB := insertAsset(orgB, "filesystem", inventory.AssetTypeMCPServer)

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	insertObs := func(orgID, endpointID, assetID, product, scope, key, permission string) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, asset_id, source_scope, source_key,
   agent_product, state, permission_state, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, 'observed', $7, $8)`,
			orgID, endpointID, assetID, scope, key, product, permission, now); err != nil {
			t.Fatalf("插入观测 %s: %v", key, err)
		}
	}
	insertObs(orgA, epA1.ID, server1, "claude-code", "mcp", "server1-a1", "observed")
	insertObs(orgA, epA2.ID, server1, "codex", "mcp", "server1-a2", "observed")
	insertObs(orgA, epA1.ID, server2, "claude-code", "mcp", "server2-a1", "observed")
	// 未获批权限的观测计入 coverage，不计入已观测 server 汇总。
	insertObs(orgA, epA2.ID, server2, "codex", "mcp", "server2-a2", "pending")
	// mcp_tool 资产不进入 MCP Server 汇总。
	insertObs(orgA, epA1.ID, tool1, "claude-code", "mcp", "tool1-a1", "observed")
	insertObs(orgB, epB.ID, serverB, "claude-code", "mcp", "server-b1", "observed")

	summary, err := store.MCPSummary(ctx, orgA)
	if err != nil {
		t.Fatalf("MCPSummary(orgA): %v", err)
	}
	if summary.Servers != 2 || summary.Endpoints != 2 || summary.Products != 2 || summary.Coverage != 1 {
		t.Fatalf("orgA 汇总 = %+v", summary)
	}
	// 产品分布只统计已观察权限的行：codex 在 server2 上的 pending 观测只计入
	// coverage，不计入产品数。
	if len(summary.ProductBreakdown) != 2 ||
		summary.ProductBreakdown[0].AgentProduct != "claude-code" || summary.ProductBreakdown[0].Count != 2 ||
		summary.ProductBreakdown[1].AgentProduct != "codex" || summary.ProductBreakdown[1].Count != 1 {
		t.Fatalf("orgA 产品分布 = %+v", summary.ProductBreakdown)
	}

	other, err := store.MCPSummary(ctx, orgB)
	if err != nil {
		t.Fatalf("MCPSummary(orgB): %v", err)
	}
	if other.Servers != 1 || other.Endpoints != 1 || other.Products != 1 || other.Coverage != 0 {
		t.Fatalf("orgB 汇总 = %+v", other)
	}
	if len(other.ProductBreakdown) != 1 || other.ProductBreakdown[0].AgentProduct != "claude-code" ||
		other.ProductBreakdown[0].Count != 1 {
		t.Fatalf("orgB 产品分布 = %+v", other.ProductBreakdown)
	}

	empty, err := store.MCPSummary(ctx, orgEmpty)
	if err != nil {
		t.Fatalf("MCPSummary(空组织): %v", err)
	}
	if empty.Servers != 0 || empty.Endpoints != 0 || empty.Products != 0 || empty.Coverage != 0 ||
		len(empty.ProductBreakdown) != 0 {
		t.Fatalf("空组织汇总 = %+v", empty)
	}
}

// 队列快照只统计活动状态；已完成/取消的终态行和 deferred run 计数保持原语义。
func TestSandboxQueueStatsCountsActiveStates(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000051"
	bootstrapOrg(ctx, t, store, orgID, "sandbox-stats", "admin")
	_, versionID := seedAggregateSkill(t, store, ctx, orgID, "skill:sandbox-stats", "sandbox-stats-content")

	newRun := func(hash string) string {
		t.Helper()
		run, err := store.CreateRun(ctx, orgID, versionID, hash, []string{"static"})
		if err != nil {
			t.Fatalf("CreateRun(%s): %v", hash, err)
		}
		return run.ID
	}
	now := time.Now().UTC()
	insertTask := func(runID, state string, createdAt time.Time) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks (organization_id, assessment_run_id, content_hash, policy_revision, state, created_at)
VALUES ($1, $2, 'sandbox-stats-content', 'rev-1', $3, $4)`,
			orgID, runID, state, createdAt); err != nil {
			t.Fatalf("插入沙箱任务(%s): %v", state, err)
		}
	}
	insertTask(newRun("sandbox-run-queued-old"), "queued", now.Add(-120*time.Second))
	insertTask(newRun("sandbox-run-queued-new"), "queued", now.Add(-5*time.Second))
	insertTask(newRun("sandbox-run-running"), "running", now.Add(-90*time.Second))
	insertTask(newRun("sandbox-run-retry"), "retry_wait", now.Add(-60*time.Second))
	insertTask(newRun("sandbox-run-failed"), "failed", now.Add(-30*time.Second))
	// 终态 completed/cancelled 不计入任何计数，也不能影响最老 queued 等待时长。
	insertTask(newRun("sandbox-run-completed"), "completed", now.Add(-3600*time.Second))
	insertTask(newRun("sandbox-run-cancelled"), "cancelled", now.Add(-3600*time.Second))

	deferredRun := newRun("sandbox-run-deferred")
	if _, err := store.pool.Exec(ctx, `
UPDATE assessment_runs
SET execution_details = jsonb_build_object('stage_states', jsonb_build_object('sandbox', 'deferred'))
WHERE id = $1`, deferredRun); err != nil {
		t.Fatalf("标记 deferred run: %v", err)
	}
	completedRun := newRun("sandbox-run-stage-completed")
	if _, err := store.pool.Exec(ctx, `
UPDATE assessment_runs
SET execution_details = jsonb_build_object('stage_states', jsonb_build_object('sandbox', 'completed'))
WHERE id = $1`, completedRun); err != nil {
		t.Fatalf("标记 completed run: %v", err)
	}

	stats, err := store.SandboxQueueStats(ctx)
	if err != nil {
		t.Fatalf("SandboxQueueStats: %v", err)
	}
	if stats.Queued != 2 || stats.Running != 1 || stats.RetryWait != 1 || stats.Failed != 1 {
		t.Fatalf("队列计数 = %+v", stats)
	}
	if stats.Deferred != 1 {
		t.Fatalf("deferred = %d，期望 1", stats.Deferred)
	}
	if stats.OldestQueuedSeconds < 115 || stats.OldestQueuedSeconds > 125 {
		t.Fatalf("最老 queued 等待 = %d 秒，期望约 120", stats.OldestQueuedSeconds)
	}
}
