package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func toolMetadata(descriptionHash string) map[string]any {
	return map[string]any{
		"server": "filesystem", "tool": "read_file", "scope": "model_visible",
		"hash": descriptionHash, "hash_version": "mcp-tool-v1",
	}
}

func findRuntimeToolDefinition(t *testing.T, items []inventory.RuntimeToolDefinition, assetID string) inventory.RuntimeToolDefinition {
	t.Helper()
	for _, item := range items {
		if item.AssetID == assetID {
			return item
		}
	}
	t.Fatalf("未找到 asset %s 的工具定义: %+v", assetID, items)
	return inventory.RuntimeToolDefinition{}
}

func TestRuntimeToolDefinitionsHashApprovalLifecycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-000000000001"
	orgB := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgA, "org-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-b", "admin-b")

	endpoint, err := store.CreateEndpoint(ctx, orgA, inventory.Endpoint{
		Hostname: "mcp-approval-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	assetID := "00000000-0000-4000-8000-000000000101"
	toolAsset := inventory.Asset{ID: assetID, AssetType: inventory.AssetTypeMCPTool, Name: "filesystem/read_file", AgentProduct: "claude-code", Observed: true}
	observation := func() inventory.EndpointAssetObservation {
		return inventory.EndpointAssetObservation{
			EndpointID: endpoint.ID, AgentProduct: "claude-code",
			SourceScope: "mcp:filesystem", SourceKey: "filesystem/read_file",
			PermissionState: "observed",
		}
	}
	v1 := inventory.AssetVersion{Version: "v1", ContentHash: "hash-a", SourceHash: "src-a", ContentState: "not_applicable"}
	obs1 := observation()
	obs1.Metadata = toolMetadata("desc-a")
	if err := store.UpsertAssetObservation(ctx, orgA, toolAsset, v1, obs1); err != nil {
		t.Fatalf("UpsertAssetObservation(v1): %v", err)
	}

	// An asset with no version hash must be classified as unknown, never
	// approved and never silently dropped.
	unknownAssetID := "00000000-0000-4000-8000-000000000102"
	unknownAsset := inventory.Asset{ID: unknownAssetID, AssetType: inventory.AssetTypeMCPTool, Name: "filesystem/list_dir", AgentProduct: "claude-code", Observed: true}
	unknownObs := inventory.EndpointAssetObservation{
		EndpointID: endpoint.ID, AgentProduct: "claude-code",
		SourceScope: "mcp:filesystem", SourceKey: "filesystem/list_dir", PermissionState: "observed",
		Metadata: map[string]any{"server": "filesystem", "tool": "list_dir", "scope": "model_visible"},
	}
	if err := store.UpsertAssetObservation(ctx, orgA, unknownAsset, inventory.AssetVersion{}, unknownObs); err != nil {
		t.Fatalf("UpsertAssetObservation(unknown): %v", err)
	}

	refreshed, err := store.RefreshRuntimeToolDefinitions(ctx, orgA)
	if err != nil {
		t.Fatalf("RefreshRuntimeToolDefinitions: %v", err)
	}
	if refreshed != 2 {
		t.Fatalf("刷新行数 = %d，期望 2", refreshed)
	}
	items, total, err := store.ListRuntimeToolDefinitions(ctx, orgA, inventory.RuntimeToolFilter{}, 50, 0)
	if err != nil {
		t.Fatalf("ListRuntimeToolDefinitions: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("total/items = %d/%d，期望 2/2: %+v", total, len(items), items)
	}
	before := findRuntimeToolDefinition(t, items, assetID)
	if before.DriftStatus != inventory.MCPToolApprovalUnapproved {
		t.Fatalf("审批前 drift_status = %q，期望 unapproved", before.DriftStatus)
	}
	if before.ContentHash != "hash-a" || before.SourceHash != "src-a" || before.DescriptionHash != "desc-a" {
		t.Fatalf("哈希字段 = %+v", before)
	}
	if unknown := findRuntimeToolDefinition(t, items, unknownAssetID); unknown.DriftStatus != inventory.MCPToolApprovalUnknown {
		t.Fatalf("未观测哈希 drift_status = %q，期望 unknown", unknown.DriftStatus)
	}

	approval, err := store.ApproveAssetHash(ctx, orgA, assetID, inventory.MCPHashKindContent, "hash-a", "首次审批", "user-1")
	if err != nil {
		t.Fatalf("ApproveAssetHash: %v", err)
	}
	if approval.Status != inventory.MCPHashApprovalApproved || approval.ApprovedBy != "user-1" || approval.Note != "首次审批" {
		t.Fatalf("审批记录 = %+v", approval)
	}
	// Re-approving the same hash is idempotent.
	if _, err := store.ApproveAssetHash(ctx, orgA, assetID, inventory.MCPHashKindContent, "hash-a", "再次审批", "user-2"); err != nil {
		t.Fatalf("重复 ApproveAssetHash: %v", err)
	}
	if _, err := store.RefreshRuntimeToolDefinitions(ctx, orgA); err != nil {
		t.Fatalf("刷新审批状态: %v", err)
	}
	items, _, err = store.ListRuntimeToolDefinitions(ctx, orgA, inventory.RuntimeToolFilter{}, 50, 0)
	if err != nil {
		t.Fatalf("ListRuntimeToolDefinitions(approved): %v", err)
	}
	approved := findRuntimeToolDefinition(t, items, assetID)
	if approved.DriftStatus != inventory.MCPToolApprovalApproved || approved.ApprovedHash != "hash-a" || approved.ApprovedHashKind != inventory.MCPHashKindContent {
		t.Fatalf("审批后 = %+v，期望 approved/hash-a", approved)
	}

	// A new definition hash on the same asset is a rug-pull against the old
	// approval until the new hash is approved separately.
	v2 := inventory.AssetVersion{Version: "v2", ContentHash: "hash-b", SourceHash: "src-b", ContentState: "not_applicable"}
	obs2 := observation()
	obs2.Metadata = toolMetadata("desc-b")
	if err := store.UpsertAssetObservation(ctx, orgA, toolAsset, v2, obs2); err != nil {
		t.Fatalf("UpsertAssetObservation(v2): %v", err)
	}
	if _, err := store.RefreshRuntimeToolDefinitions(ctx, orgA); err != nil {
		t.Fatalf("刷新漂移状态: %v", err)
	}
	items, _, err = store.ListRuntimeToolDefinitions(ctx, orgA, inventory.RuntimeToolFilter{}, 50, 0)
	if err != nil {
		t.Fatalf("ListRuntimeToolDefinitions(drift): %v", err)
	}
	drifted := findRuntimeToolDefinition(t, items, assetID)
	if drifted.DriftStatus != inventory.MCPToolApprovalDrift || drifted.ApprovedHash != "hash-a" || drifted.ContentHash != "hash-b" {
		t.Fatalf("漂移 = %+v，期望 drift/hash-a → hash-b", drifted)
	}
	driftPage, driftTotal, err := store.ListRuntimeToolDefinitions(ctx, orgA, inventory.RuntimeToolFilter{Status: inventory.MCPToolApprovalDrift}, 50, 0)
	if err != nil {
		t.Fatalf("按状态过滤: %v", err)
	}
	if driftTotal != 1 || len(driftPage) != 1 || driftPage[0].AssetID != assetID {
		t.Fatalf("drift 过滤 = %d/%+v", driftTotal, driftPage)
	}
	if _, _, err := store.ListRuntimeToolDefinitions(ctx, orgA, inventory.RuntimeToolFilter{Status: "bogus"}, 50, 0); !errors.Is(err, inventory.ErrInvalidFilter) {
		t.Fatalf("非法 status 错误 = %v，期望 ErrInvalidFilter", err)
	}

	revoked, err := store.RevokeAssetHash(ctx, orgA, assetID, inventory.MCPHashKindContent, "hash-a", "user-3")
	if err != nil {
		t.Fatalf("RevokeAssetHash: %v", err)
	}
	if revoked.Status != inventory.MCPHashApprovalRevoked {
		t.Fatalf("撤销状态 = %q", revoked.Status)
	}
	if _, err := store.RefreshRuntimeToolDefinitions(ctx, orgA); err != nil {
		t.Fatalf("刷新撤销状态: %v", err)
	}
	items, _, err = store.ListRuntimeToolDefinitions(ctx, orgA, inventory.RuntimeToolFilter{}, 50, 0)
	if err != nil {
		t.Fatalf("ListRuntimeToolDefinitions(revoked): %v", err)
	}
	if got := findRuntimeToolDefinition(t, items, assetID); got.DriftStatus != inventory.MCPToolApprovalUnapproved || got.ApprovedHash != "" {
		t.Fatalf("撤销后 = %+v，期望 unapproved 且无 approved_hash", got)
	}

	// Organization isolation and unknown asset handling.
	if _, err := store.ApproveAssetHash(ctx, orgB, assetID, inventory.MCPHashKindContent, "hash-b", "", "user-b"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("跨组织审批错误 = %v，期望 ErrNotFound", err)
	}
	if _, err := store.RevokeAssetHash(ctx, orgA, assetID, inventory.MCPHashKindContent, "missing", "user-1"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("撤销不存在审批错误 = %v，期望 ErrNotFound", err)
	}
	if _, err := store.ApproveAssetHash(ctx, orgA, assetID, "bogus", "hash-a", "", "user-1"); !errors.Is(err, inventory.ErrInvalidHashApproval) {
		t.Fatalf("非法 hash_kind 错误 = %v，期望 ErrInvalidHashApproval", err)
	}
	if orgBItems, orgBTotal, err := store.ListRuntimeToolDefinitions(ctx, orgB, inventory.RuntimeToolFilter{}, 50, 0); err != nil {
		t.Fatalf("orgB 列表: %v", err)
	} else if orgBTotal != 0 || len(orgBItems) != 0 {
		t.Fatalf("orgB 可见 = %d/%+v，期望空", orgBTotal, orgBItems)
	}
}
