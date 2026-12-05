package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// TestSummarizeAuditGroupsActorsAndOutcomes verifies that the single-pass
// GROUPING SETS summary keeps the per-actor totals, display identity and the
// outcome buckets (including the time window).
func TestSummarizeAuditGroupsActorsAndOutcomes(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d1"
	bootstrapOrg(ctx, t, store, orgID, "org-audit-summary", "admin")

	var adminID string
	if err := store.pool.QueryRow(ctx,
		`SELECT id::text FROM users WHERE organization_id = $1 AND username = 'admin'`, orgID).Scan(&adminID); err != nil {
		t.Fatalf("查询管理员: %v", err)
	}
	agentID := "agent-install-1"
	insert := func(actorID, actorType, action, result string, at time.Time) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, `
INSERT INTO audit_records (organization_id, actor_id, actor_type, action, result, created_at)
VALUES ($1, $2, $3, $4, $5, $6)`, orgID, actorID, actorType, action, result, at); err != nil {
			t.Fatalf("插入审计记录: %v", err)
		}
	}
	now := time.Now().UTC()
	insert(adminID, "user", "user.create", "success", now.Add(-2*time.Hour))
	insert(adminID, "user", "user.disable", "denied", now.Add(-90*time.Minute))
	insert(agentID, "agent", "endpoint.heartbeat", "requested", now.Add(-time.Hour))
	old := now.Add(-72 * time.Hour)
	insert(adminID, "user", "user.create", "success", old)

	summary, err := store.SummarizeAudit(ctx, orgID, nil, nil)
	if err != nil {
		t.Fatalf("SummarizeAudit: %v", err)
	}
	if summary.Total != 4 {
		t.Fatalf("total = %d，期望 4", summary.Total)
	}
	if len(summary.Actors) != 2 || summary.Actors[0].ActorID != adminID || summary.Actors[0].Count != 3 {
		t.Fatalf("actors = %+v", summary.Actors)
	}
	if summary.Actors[0].ActorName != "管理员" || summary.Actors[0].ActorUsername != "admin" {
		t.Fatalf("admin 身份 = %+v", summary.Actors[0])
	}
	if summary.Actors[1].ActorID != agentID || summary.Actors[1].Count != 1 ||
		summary.Actors[1].ActorName != "" || summary.Actors[1].ActorUsername != "" {
		t.Fatalf("agent 汇总 = %+v", summary.Actors[1])
	}
	if summary.Outcomes[audit.OutcomeSuccess] != 2 || summary.Outcomes[audit.OutcomeRequested] != 1 ||
		summary.Outcomes[audit.OutcomeFailed] != 1 || summary.Outcomes[audit.OutcomeUnavailable] != 0 {
		t.Fatalf("outcomes = %+v", summary.Outcomes)
	}

	// The summary time window must exclude the older row from every bucket.
	since := now.Add(-24 * time.Hour)
	windowed, err := store.SummarizeAudit(ctx, orgID, &since, nil)
	if err != nil {
		t.Fatalf("SummarizeAudit(window): %v", err)
	}
	if windowed.Total != 3 || windowed.Actors[0].Count != 2 ||
		windowed.Outcomes[audit.OutcomeSuccess] != 1 {
		t.Fatalf("窗口汇总 = %+v", windowed)
	}
}

// TestListAuditOrganizationsIncludesEventsWithoutHead verifies the loose index
// scan still returns organizations whose chain head row is missing.
func TestListAuditOrganizationsIncludesEventsWithoutHead(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	withHead := "00000000-0000-4000-8000-0000000000e1"
	withoutHead := "00000000-0000-4000-8000-0000000000e2"
	bootstrapOrg(ctx, t, store, withHead, "org-head", "admin")
	bootstrapOrg(ctx, t, store, withoutHead, "org-no-head", "admin")

	orgs, err := store.ListAuditOrganizations(ctx)
	if err != nil {
		t.Fatalf("ListAuditOrganizations(empty): %v", err)
	}
	if len(orgs) != 0 {
		t.Fatalf("空账本组织列表 = %v", orgs)
	}

	appendLedger(t, store, withHead, "endpoint.disable")
	appendLedger(t, store, withoutHead, "endpoint.disable")
	if _, err := store.pool.Exec(ctx, `DELETE FROM audit_chain_heads WHERE organization_id = $1`, withoutHead); err != nil {
		t.Fatalf("删除链头: %v", err)
	}

	orgs, err = store.ListAuditOrganizations(ctx)
	if err != nil {
		t.Fatalf("ListAuditOrganizations: %v", err)
	}
	if len(orgs) != 2 || orgs[0] != withHead || orgs[1] != withoutHead {
		t.Fatalf("组织列表 = %v", orgs)
	}
}

// TestAuditOrganizationsBeforeUsesIndexProbes checks the expired-organization
// scan: only organizations with rows older than the cutoff and no active global
// legal hold are returned.
func TestAuditOrganizationsBeforeUsesIndexProbes(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	expiredOrg := "00000000-0000-4000-8000-0000000000f1"
	freshOrg := "00000000-0000-4000-8000-0000000000f2"
	bootstrapOrg(ctx, t, store, expiredOrg, "org-expired", "admin")
	bootstrapOrg(ctx, t, store, freshOrg, "org-fresh", "admin")

	entry := ledgerEntry("endpoint.disable")
	entry.OccurredAt = time.Now().UTC().Add(-60 * 24 * time.Hour)
	if _, err := store.AppendAuditEvent(ctx, expiredOrg, entry); err != nil {
		t.Fatalf("AppendAuditEvent(expired): %v", err)
	}
	fresh := ledgerEntry("endpoint.disable")
	fresh.OccurredAt = time.Now().UTC()
	if _, err := store.AppendAuditEvent(ctx, freshOrg, fresh); err != nil {
		t.Fatalf("AppendAuditEvent(fresh): %v", err)
	}

	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	orgs, err := store.AuditOrganizationsBefore(ctx, cutoff)
	if err != nil {
		t.Fatalf("AuditOrganizationsBefore: %v", err)
	}
	if len(orgs) != 1 || orgs[0] != expiredOrg {
		t.Fatalf("待清理组织 = %v", orgs)
	}

	if _, err := store.CreateAuditLegalHold(ctx, expiredOrg, audit.LegalHold{
		Scope: audit.LegalHoldScopeGlobal, Reason: "litigation", CreatedBy: "admin",
	}); err != nil {
		t.Fatalf("CreateAuditLegalHold: %v", err)
	}
	orgs, err = store.AuditOrganizationsBefore(ctx, cutoff)
	if err != nil {
		t.Fatalf("AuditOrganizationsBefore(hold): %v", err)
	}
	if len(orgs) != 0 {
		t.Fatalf("全局法律保留下的组织 = %v", orgs)
	}
}

// TestListModelUsageObservationsTotalPastLastPage verifies the fused total/page
// statement still reports the filtered total when the requested offset is past
// the last row.
func TestListModelUsageObservationsTotalPastLastPage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000f3"
	bootstrapOrg(ctx, t, store, orgID, "org-model-obs", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "obs-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	asset := inventory.Asset{
		ID: "00000000-0000-4000-8000-0000000000f4", AssetType: inventory.AssetTypeModelEndpoint,
		Name: "codex:model", AgentProduct: "codex", Observed: true,
	}
	version := inventory.AssetVersion{Version: "1", ContentHash: "hash-obs", ContentState: "pending_upload", ByteSize: 1}
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version,
		modelObservation(endpoint.ID, "codex", "codex-user-config", "codex:model",
			map[string]any{"model": "deepseek-flash", "model_provider": "deepseek"})); err != nil {
		t.Fatalf("UpsertAssetObservation: %v", err)
	}

	items, total, err := store.ListModelUsageObservations(ctx, orgID, "model:deepseek:deepseek-flash", "", "", 0, 50)
	if err != nil {
		t.Fatalf("ListModelUsageObservations: %v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("第一页 = %d 条，total = %d", len(items), total)
	}

	items, total, err = store.ListModelUsageObservations(ctx, orgID, "model:deepseek:deepseek-flash", "", "", 10, 50)
	if err != nil {
		t.Fatalf("ListModelUsageObservations(offset): %v", err)
	}
	if len(items) != 0 || total != 1 {
		t.Fatalf("越界页 = %d 条，total = %d，期望 0 条、total 1", len(items), total)
	}
}
