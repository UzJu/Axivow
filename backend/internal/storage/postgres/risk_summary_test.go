package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// TestListAssetRiskSummariesAggregatesStoredSources exercises the batch
// aggregation against PostgreSQL. newTestStore skips when the local test
// database is unavailable; it never fabricates a pass without a database.
func TestListAssetRiskSummariesAggregatesStoredSources(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-000000000001"
	orgB := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgA, "org-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-b", "admin-b")

	skillID := "00000000-0000-4000-8000-000000000101"
	skillV1 := "00000000-0000-4000-8000-000000000201"
	skillV2 := "00000000-0000-4000-8000-000000000202"
	skillRun := "00000000-0000-4000-8000-000000000301"
	agentID := "00000000-0000-4000-8000-000000000401"
	missingID := "00000000-0000-4000-8000-000000000501"
	orgBID := "00000000-0000-4000-8000-000000000601"

	if _, err := store.pool.Exec(ctx, `
INSERT INTO assets (id, organization_id, asset_type, name, observed, approved)
VALUES ($1, $2, 'skill', 'deploy-helper', true, false),
       ($3, $2, 'agent', 'claude-code', true, true)`, skillID, orgA, agentID); err != nil {
		t.Fatalf("插入资产: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO assets (id, organization_id, asset_type, name, observed, approved)
VALUES ($1, $2, 'skill', 'other-org-skill', true, false)`, orgBID, orgB); err != nil {
		t.Fatalf("插入其他组织资产: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO asset_versions (id, organization_id, asset_id, version, content_hash)
VALUES ($1, $2, $3, 'v1', 'hash-v1'),
       ($4, $2, $3, 'v2', 'hash-v2')`, skillV1, orgA, skillID, skillV2); err != nil {
		t.Fatalf("插入资产版本: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO assessment_runs (id, organization_id, asset_version_id, request_hash, state, completed_at)
VALUES ($1, $2, $3, 'req-1', 'completed', now())`, skillRun, orgA, skillV1); err != nil {
		t.Fatalf("插入评估任务: %v", err)
	}
	// One counted high finding, one resolved low finding, and one coverage gap.
	// Only the first may enter finding_count / by_severity / risk_level.
	if _, err := store.pool.Exec(ctx, `
INSERT INTO findings (organization_id, assessment_run_id, asset_id, asset_version_id, content_hash, category, severity, detector, state)
VALUES ($1, $2, $3, $4, 'hash-v1', 'unsafe.execution', 'high', 'static', 'open'),
       ($1, $2, $3, $4, 'hash-v1', 'credential.access', 'low', 'static', 'resolved'),
       ($1, $2, $3, $4, 'hash-v1', 'coverage.ast', 'medium', 'static', 'open')`,
		orgA, skillRun, skillID, skillV1); err != nil {
		t.Fatalf("插入 findings: %v", err)
	}

	endpoint, err := store.CreateEndpoint(ctx, orgA, inventory.Endpoint{
		Hostname: "risk-summary-a", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	mcpID := "00000000-0000-4000-8000-000000000102"
	mcpAsset := inventory.Asset{
		ID: mcpID, AssetType: inventory.AssetTypeMCPServer, Name: "filesystem",
		AgentProduct: "claude-code", Observed: true, Approved: false,
	}
	mcpVersion := inventory.AssetVersion{Version: "v1", ContentHash: "mcp-hash", SourceHash: "mcp-src", ContentState: "not_applicable"}
	mcpObservation := inventory.EndpointAssetObservation{
		EndpointID: endpoint.ID, AgentProduct: "claude-code",
		SourceScope: "mcp:filesystem", SourceKey: "filesystem", PermissionState: "observed",
		Metadata: map[string]any{"transport": "http", "command": "npx filesystem"},
	}
	if err := store.UpsertAssetObservation(ctx, orgA, mcpAsset, mcpVersion, mcpObservation); err != nil {
		t.Fatalf("UpsertAssetObservation: %v", err)
	}

	items, err := store.ListAssetRiskSummaries(ctx, orgA, []string{skillID, mcpID, agentID, missingID, orgBID})
	if err != nil {
		t.Fatalf("ListAssetRiskSummaries: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("返回 %d 个资产，期望 3（忽略不存在与其他组织）: %+v", len(items), items)
	}
	if items[0].AssetID != skillID || items[1].AssetID != mcpID || items[2].AssetID != agentID {
		t.Fatalf("顺序未跟随输入: %+v", items)
	}

	skill := items[0]
	if len(skill.Sources) != 1 {
		t.Fatalf("skill sources = %+v", skill.Sources)
	}
	skillSource := skill.Sources[0]
	if skillSource.Source != inventory.RiskSourceSkillFindings {
		t.Fatalf("skill source = %s", skillSource.Source)
	}
	if skillSource.FindingCount != 1 || skillSource.OpenFindingCount != 1 || skillSource.CoverageGapCount != 1 {
		t.Fatalf("skill 计数 = %+v，覆盖率缺口不得进入 finding_count", skillSource)
	}
	if skillSource.BySeverity.Critical != 0 || skillSource.BySeverity.High != 1 ||
		skillSource.BySeverity.Medium != 0 || skillSource.BySeverity.Low != 0 || skillSource.BySeverity.Info != 0 {
		t.Fatalf("by_severity = %+v", skillSource.BySeverity)
	}
	if skillSource.RiskLevel != inventory.RiskLevelHigh {
		t.Fatalf("skill risk_level = %s", skillSource.RiskLevel)
	}
	if skillSource.AssessmentState != inventory.AssessmentStateCompleted {
		t.Fatalf("assessment_state = %s", skillSource.AssessmentState)
	}
	if skillSource.LastAssessedAt == nil || skillSource.LastSeenAt == nil {
		t.Fatalf("时间字段缺失: %+v", skillSource)
	}
	if !hasString(skillSource.Limitations, "latest_version_not_assessed") {
		t.Fatalf("最新版本未检测应写入 limitations: %+v", skillSource.Limitations)
	}

	mcp := items[1]
	if len(mcp.Sources) != 1 || mcp.Sources[0].Source != inventory.RiskSourceMCPConfig {
		t.Fatalf("mcp sources = %+v", mcp.Sources)
	}
	mcpSource := mcp.Sources[0]
	if mcpSource.RiskLevel != inventory.RiskLevelMedium {
		t.Fatalf("mcp risk_level = %s", mcpSource.RiskLevel)
	}
	if mcpSource.FindingCount == 0 || mcpSource.BySeverity.Medium == 0 {
		t.Fatalf("mcp 计数 = %+v", mcpSource)
	}
	if mcpSource.AssessmentState != inventory.AssessmentStateCompleted {
		t.Fatalf("mcp assessment_state = %s", mcpSource.AssessmentState)
	}

	agent := items[2]
	if len(agent.Sources) != 0 {
		t.Fatalf("agent 不应有直接来源: %+v", agent.Sources)
	}
	if agent.RiskState != inventory.RiskStateUnknown || agent.RiskLevel != inventory.RiskLevelUnknown {
		t.Fatalf("agent 状态 = %s/%s", agent.RiskState, agent.RiskLevel)
	}

	empty, err := store.ListAssetRiskSummaries(ctx, orgA, nil)
	if err != nil {
		t.Fatalf("空列表: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("空列表返回 %d 项", len(empty))
	}
}

func hasString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
