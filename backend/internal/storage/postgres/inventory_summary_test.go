package postgres

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func seedInventoryObservation(t *testing.T, store *Store, ctx context.Context, orgID string,
	asset inventory.Asset, obs inventory.EndpointAssetObservation) {
	t.Helper()
	obs.Metadata = cloneMetadata(obs.Metadata)
	if err := store.UpsertAssetObservation(ctx, orgID, asset, inventory.AssetVersion{
		Version: "1.0.0", ContentHash: "hash-" + asset.ID, ContentState: "pending_upload",
	}, obs); err != nil {
		t.Fatalf("UpsertAssetObservation(%s/%s): %v", obs.AgentProduct, obs.SourceKey, err)
	}
}

func cloneMetadata(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func TestEndpointInventorySummariesBatchesWithoutChangingResults(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	hostA := newAssetTestEndpoint(t, store, ctx, orgID, "summary-host-a")
	hostB := newAssetTestEndpoint(t, store, ctx, orgID, "summary-host-b")

	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000201", AssetType: inventory.AssetTypeSkill,
			Name: "skill-positive", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "user-settings",
			SourceKey: "skill-positive", SourcePath: "/skills/positive", PermissionState: "observed",
			Metadata: map[string]any{"fixture": "positive"},
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000202", AssetType: inventory.AssetTypeSkill,
			Name: "skill-coverage", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "user-settings",
			SourceKey: "skill-coverage", PermissionState: "not_found",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000203", AssetType: inventory.AssetTypeAgent,
			Name: "Claude Code", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostB, AgentProduct: "claude-code", SourceScope: "installations",
			SourceKey: "cli", PermissionState: "observed",
			Metadata: map[string]any{"surface": "cli"},
		})
	// A model declaration and the provider configuration it references: the
	// batch path must resolve and classify them exactly like EndpointAssets.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000204", AssetType: inventory.AssetTypeModelEndpoint,
			Name: "gpt-4o", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "models",
			SourceKey: "decl", PermissionState: "observed",
			Metadata: map[string]any{"model_provider": "openai", "model": "gpt-4o"},
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000205", AssetType: inventory.AssetTypeModelEndpoint,
			Name: "openai provider", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "models",
			SourceKey: "provider", PermissionState: "observed",
			Metadata: map[string]any{"provider": "openai", "base_url": "https://api.openai.com/v1"},
		})
	if err := store.ReplaceDiscoveryScopes(ctx, orgID, hostA, "claude-code", []inventory.DiscoveryScope{
		{ScopeKey: "user", Kind: "user", Path: "/home", Complete: true, AssetCount: 2},
		{ScopeKey: "project", Kind: "project", Path: "/work", Complete: false, AssetCount: 0, Reason: "denied"},
	}, true); err != nil {
		t.Fatalf("ReplaceDiscoveryScopes: %v", err)
	}

	ids := []string{hostA, hostB, "00000000-0000-4000-8000-00000000ffff"}
	items, err := store.EndpointInventorySummaries(ctx, orgID, ids)
	if err != nil {
		t.Fatalf("EndpointInventorySummaries: %v", err)
	}
	if len(items) != len(ids) {
		t.Fatalf("items = %d，期望 %d", len(items), len(ids))
	}
	for i, endpointID := range ids {
		if items[i].EndpointID != endpointID {
			t.Fatalf("items[%d].EndpointID = %q，期望 %q", i, items[i].EndpointID, endpointID)
		}
		wantAssets, err := store.EndpointAssets(ctx, orgID, endpointID, "")
		if err != nil {
			t.Fatalf("EndpointAssets: %v", err)
		}
		if wantAssets == nil {
			wantAssets = []inventory.EndpointAsset{}
		}
		// EndpointInventorySummaries historically applied these model-endpoint
		// decorations to the per-endpoint asset list, so the expected value goes
		// through the same post-processing.
		inventory.ResolveModelEndpointAddresses(wantAssets)
		inventory.AssignModelEndpointIdentities(wantAssets)
		for i := range wantAssets {
			if wantAssets[i].AssetType == inventory.AssetTypeModelEndpoint {
				wantAssets[i].AddressClass = inventory.ClassifyEndpointMetadata(wantAssets[i].Metadata)
			}
		}
		if !reflect.DeepEqual(items[i].Assets, wantAssets) {
			t.Fatalf("%s assets = %+v，期望 %+v", endpointID, items[i].Assets, wantAssets)
		}
		wantCoverage, err := store.EndpointCoverage(ctx, orgID, endpointID, "")
		if err != nil {
			t.Fatalf("EndpointCoverage: %v", err)
		}
		if wantCoverage == nil {
			wantCoverage = []inventory.EndpointAsset{}
		}
		if !reflect.DeepEqual(items[i].Coverage, wantCoverage) {
			t.Fatalf("%s coverage = %+v，期望 %+v", endpointID, items[i].Coverage, wantCoverage)
		}
		wantScopes, err := store.ListDiscoveryScopes(ctx, orgID, endpointID)
		if err != nil {
			t.Fatalf("ListDiscoveryScopes: %v", err)
		}
		if wantScopes == nil {
			wantScopes = []inventory.DiscoveryScope{}
		}
		if !reflect.DeepEqual(items[i].Scopes, wantScopes) {
			t.Fatalf("%s scopes = %+v，期望 %+v", endpointID, items[i].Scopes, wantScopes)
		}
	}

	// The empty summaries must still be non-nil arrays, matching the HTTP
	// handler's contract.
	if items[2].Assets == nil || items[2].Coverage == nil || items[2].Scopes == nil {
		t.Fatalf("空端点摘要应为空数组: %+v", items[2])
	}
}

func TestProductSummaryAggregatesAcrossEndpoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	hostA := newAssetTestEndpoint(t, store, ctx, orgID, "product-host-a")
	hostB := newAssetTestEndpoint(t, store, ctx, orgID, "product-host-b")

	seed := func(assetID string, assetType inventory.AssetType, product, name, scope, key, permission string, metadata map[string]any) {
		seedInventoryObservation(t, store, ctx, orgID,
			inventory.Asset{ID: assetID, AssetType: assetType, Name: name, AgentProduct: product, Observed: true},
			inventory.EndpointAssetObservation{
				EndpointID: hostA, AgentProduct: product, SourceScope: scope, SourceKey: key,
				PermissionState: permission, Metadata: metadata,
			})
	}
	// hostA, claude-code: two identified agents (two surfaces), one skill and
	// one MCP server; one coverage gap that must not count as an asset.
	seed("00000000-0000-4000-8000-000000000301", inventory.AssetTypeAgent, "claude-code", "Claude Code", "installations", "cli", "observed",
		map[string]any{"surface": "cli", "product_version": "2.0.0"})
	seed("00000000-0000-4000-8000-000000000302", inventory.AssetTypeAgent, "claude-code", "Claude Desktop", "installations", "desktop", "observed",
		map[string]any{"surface": "desktop", "product_version": "2.0.0"})
	seed("00000000-0000-4000-8000-000000000303", inventory.AssetTypeSkill, "claude-code", "skill-a", "user-settings", "skill-a", "observed",
		map[string]any{"product_version": "1.5.0"})
	seed("00000000-0000-4000-8000-000000000304", inventory.AssetTypeMCPServer, "claude-code", "mcp-a", "user-settings", "mcp-a", "observed", nil)
	seed("00000000-0000-4000-8000-000000000305", inventory.AssetTypeSkill, "claude-code", "skill-missing", "user-settings", "skill-missing", "not_found", nil)
	// Model declaration and provider configuration share one identity.
	seed("00000000-0000-4000-8000-000000000306", inventory.AssetTypeModelEndpoint, "claude-code", "gpt-4o", "models", "decl", "observed",
		map[string]any{"model_provider": "openai", "model": "gpt-4o", "base_url": "https://api.openai.com/v1"})
	seed("00000000-0000-4000-8000-000000000307", inventory.AssetTypeModelEndpoint, "claude-code", "openai provider", "models", "provider", "observed",
		map[string]any{"provider": "openai", "base_url": "https://api.openai.com/v1"})

	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000318", AssetType: inventory.AssetTypeSkill,
			Name: "skill-b", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostB, AgentProduct: "claude-code", SourceScope: "user-settings",
			SourceKey: "skill-b", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000319", AssetType: inventory.AssetTypeAgent,
			Name: "Claude Code", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostB, AgentProduct: "claude-code", SourceScope: "installations",
			SourceKey: "unreadable", PermissionState: "permission_denied",
			Metadata: map[string]any{"surface": "cli"},
		})
	// codex only exists on hostA and must not leak into claude-code aggregates.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000321", AssetType: inventory.AssetTypeSkill,
			Name: "skill-codex", AgentProduct: "codex", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "codex", SourceScope: "user-settings",
			SourceKey: "skill-codex", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000322", AssetType: inventory.AssetTypeAgent,
			Name: "Codex", AgentProduct: "codex", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "codex", SourceScope: "installations",
			SourceKey: "cli", PermissionState: "observed",
			Metadata: map[string]any{"surface": "cli", "product_version": "0.174.0"},
		})
	// Config-only and not_found-only products are not installed Agents and must
	// not appear in the product view, even though their assets are observed.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000323", AssetType: inventory.AssetTypePrompt,
			Name: "shared AGENTS.md", AgentProduct: "cline", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "cline", SourceScope: "user-settings",
			SourceKey: "cline-config", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000324", AssetType: inventory.AssetTypeAgent,
			Name: "Kiro", AgentProduct: "kiro", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "kiro", SourceScope: "installations",
			SourceKey: "declared-cli", PermissionState: "not_found",
		})
	// Product-less observation feeds the unattributed stat, not the product view.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000331", AssetType: inventory.AssetTypeSkill,
			Name: "legacy-skill", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, SourceScope: "legacy", SourceKey: "legacy-skill",
			PermissionState: "observed",
		})

	// 写入路径只标记脏桶，读取汇总前先投影一次。
	if _, err := store.ProjectInventoryRollups(ctx, 100); err != nil {
		t.Fatalf("ProjectInventoryRollups: %v", err)
	}
	products, next, err := store.ListProductSummaries(ctx, orgID, "", 10, "", "")
	if err != nil {
		t.Fatalf("ListProductSummaries: %v", err)
	}
	if next != "" {
		t.Fatalf("next = %q，期望空", next)
	}
	if len(products) != 2 {
		t.Fatalf("products = %+v，期望 2 个", products)
	}
	claude := products[0]
	wantClaude := inventory.ProductSummary{
		AgentProduct:  "claude-code",
		EndpointCount: 2,
		AssetCount:    7,
		// One not_found skill and one permission_denied agent install are both
		// current coverage gaps (not identified assets).
		CoverageCount: 2,
		Versions:      []string{"1.5.0", "2.0.0"},
		Components: map[string]int{
			"model_endpoint": 2,
			"mcp_server":     1,
			"skill":          2,
		},
		InstallSurfaces:   map[string]int{"cli": 1, "desktop": 1},
		InstallUnreadable: 1,
		ModelTotal:        1,
		ModelRelay:        0,
		ModelClasses:      map[string]int{"official": 1},
		RiskAssetIDs: []string{
			"00000000-0000-4000-8000-000000000303",
			"00000000-0000-4000-8000-000000000304",
			"00000000-0000-4000-8000-000000000318",
		},
	}
	if !reflect.DeepEqual(claude, wantClaude) {
		t.Fatalf("claude-code summary = %+v\n期望 %+v", claude, wantClaude)
	}
	if products[1].AgentProduct != "codex" || products[1].EndpointCount != 1 || products[1].AssetCount != 2 {
		t.Fatalf("codex summary = %+v", products[1])
	}

	// Search matches both the product name and observed asset names through the
	// uncorrelated subqueries.
	for _, query := range []string{"claude", "Desktop"} {
		found, _, err := store.ListProductSummaries(ctx, orgID, "", 10, query, "")
		if err != nil {
			t.Fatalf("ListProductSummaries(%q): %v", query, err)
		}
		if len(found) != 1 || found[0].AgentProduct != "claude-code" {
			t.Fatalf("search %q = %+v", query, found)
		}
	}
	// The endpoint filter keeps only products observed on that host.
	found, _, err := store.ListProductSummaries(ctx, orgID, "", 10, "", hostB)
	if err != nil {
		t.Fatalf("ListProductSummaries(endpoint): %v", err)
	}
	if len(found) != 1 || found[0].AgentProduct != "claude-code" {
		t.Fatalf("endpoint filter = %+v", found)
	}
	total, err := store.CountProductSummaries(ctx, orgID, "", hostB)
	if err != nil || total != 1 {
		t.Fatalf("CountProductSummaries = %d, err = %v", total, err)
	}
	total, err = store.CountProductSummaries(ctx, orgID, "", "")
	if err != nil || total != 2 {
		t.Fatalf("CountProductSummaries(all) = %d, err = %v", total, err)
	}

	// Cursor pagination stays product-ordered while the per-page detail
	// aggregates stay scoped to the returned page.
	first, next, err := store.ListProductSummaries(ctx, orgID, "", 1, "", "")
	if err != nil {
		t.Fatalf("ListProductSummaries(page1): %v", err)
	}
	if len(first) != 1 || first[0].AgentProduct != "claude-code" || next != "claude-code" {
		t.Fatalf("page1 = %+v, next = %q", first, next)
	}
	second, next2, err := store.ListProductSummaries(ctx, orgID, next, 1, "", "")
	if err != nil {
		t.Fatalf("ListProductSummaries(page2): %v", err)
	}
	if len(second) != 1 || second[0].AgentProduct != "codex" || next2 != "" {
		t.Fatalf("page2 = %+v, next = %q", second, next2)
	}
}

func TestOrgInventoryStatsCombinesComponentAndUnattributedScans(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	hostA := newAssetTestEndpoint(t, store, ctx, orgID, "stats-host-a")
	hostB := newAssetTestEndpoint(t, store, ctx, orgID, "stats-host-b")

	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000401", AssetType: inventory.AssetTypeSkill,
			Name: "skill-a", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "user-settings",
			SourceKey: "skill-a", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000402", AssetType: inventory.AssetTypeSkill,
			Name: "skill-b", AgentProduct: "codex", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostB, AgentProduct: "codex", SourceScope: "user-settings",
			SourceKey: "skill-b", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000403", AssetType: inventory.AssetTypeMCPServer,
			Name: "mcp", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "user-settings",
			SourceKey: "mcp", PermissionState: "observed",
		})
	// Coverage gaps count in neither component totals nor unattributed.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000404", AssetType: inventory.AssetTypeSkill,
			Name: "skill-missing", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "user-settings",
			SourceKey: "skill-missing", PermissionState: "not_found",
		})
	// No product at all: unattributed.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000405", AssetType: inventory.AssetTypeSkill,
			Name: "legacy", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, SourceScope: "legacy", SourceKey: "legacy",
			PermissionState: "observed",
		})
	// Agent installation evidence is what makes a product an AI product.
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000406", AssetType: inventory.AssetTypeAgent,
			Name: "claude", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostA, AgentProduct: "claude-code", SourceScope: "agent",
			SourceKey: "claude", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000408", AssetType: inventory.AssetTypeAgent,
			Name: "codex", AgentProduct: "codex", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostB, AgentProduct: "codex", SourceScope: "agent",
			SourceKey: "codex", PermissionState: "observed",
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000407", AssetType: inventory.AssetTypePrompt,
			Name: "AGENTS.md", AgentProduct: "cursor", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: hostB, AgentProduct: "cursor", SourceScope: "agents-md",
			SourceKey: "AGENTS.md", PermissionState: "observed",
		})

	// 写入路径只标记脏桶，读取汇总前先投影一次。
	if _, err := store.ProjectInventoryRollups(ctx, 100); err != nil {
		t.Fatalf("ProjectInventoryRollups: %v", err)
	}
	stats, err := store.OrgInventoryStats(ctx, orgID)
	if err != nil {
		t.Fatalf("OrgInventoryStats: %v", err)
	}
	if stats.Endpoints != 2 || stats.StatusCounts[string(inventory.EndpointRegistered)] != 2 {
		t.Fatalf("endpoint stats = %+v", stats)
	}
	if stats.Unattributed != 1 {
		t.Fatalf("Unattributed = %d，期望 1", stats.Unattributed)
	}
	// cursor 只有 AGENTS.md 指令文件，没有安装证据：它仍计入组件统计，
	// 但不能作为 AI 产品出现在产品清单里。
	wantComponents := map[string]int{"skill": 3, "mcp_server": 1, "prompt": 1}
	if !reflect.DeepEqual(stats.Components, wantComponents) || stats.ComponentTotal != 5 {
		t.Fatalf("Components = %+v, total = %d", stats.Components, stats.ComponentTotal)
	}
	if !reflect.DeepEqual(stats.AgentProducts, []string{"claude-code", "codex"}) {
		t.Fatalf("AgentProducts = %v", stats.AgentProducts)
	}
}

// TestObservedAgentProductsDeduplicatesAcrossEndpoints 证明同一产品安装在多台
// 终端时，产品清单与计数只出现一次。
func TestObservedAgentProductsDeduplicatesAcrossEndpoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	hostA := newAssetTestEndpoint(t, store, ctx, orgID, "dedupe-host-a")
	hostB := newAssetTestEndpoint(t, store, ctx, orgID, "dedupe-host-b")
	for i, host := range []string{hostA, hostB} {
		seedInventoryObservation(t, store, ctx, orgID,
			inventory.Asset{ID: fmt.Sprintf("00000000-0000-4000-8000-00000000050%d", i), AssetType: inventory.AssetTypeSkill,
				Name: "skill", AgentProduct: "claude-code", Observed: true},
			inventory.EndpointAssetObservation{
				EndpointID: host, AgentProduct: "claude-code", SourceScope: "user-settings",
				SourceKey: "skill", PermissionState: "observed",
			})
		seedInventoryObservation(t, store, ctx, orgID,
			inventory.Asset{ID: fmt.Sprintf("00000000-0000-4000-8000-00000000051%d", i), AssetType: inventory.AssetTypeAgent,
				Name: "claude", AgentProduct: "claude-code", Observed: true},
			inventory.EndpointAssetObservation{
				EndpointID: host, AgentProduct: "claude-code", SourceScope: "agent",
				SourceKey: "claude", PermissionState: "observed",
			})
	}

	// 写入路径只标记脏桶，读取汇总前先投影一次。
	if _, err := store.ProjectInventoryRollups(ctx, 100); err != nil {
		t.Fatalf("ProjectInventoryRollups: %v", err)
	}
	products, err := store.observedAgentProducts(ctx, orgID)
	if err != nil {
		t.Fatalf("observedAgentProducts: %v", err)
	}
	if !reflect.DeepEqual(products, []string{"claude-code"}) {
		t.Fatalf("AgentProducts = %v，期望去重后的 claude-code", products)
	}
}

// TestObservedAgentProductsIgnoresNotFoundPlaceholders 证明未安装产品的
// not_found 安装占位行与候选提示词不会把它变成 AI 产品（Antigravity/DSH 场景）。
func TestObservedAgentProductsIgnoresNotFoundPlaceholders(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	host := newAssetTestEndpoint(t, store, ctx, orgID, "missing-product-host")

	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000601", AssetType: inventory.AssetTypeAgent,
			Name: "Antigravity", AgentProduct: "antigravity", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: host, AgentProduct: "antigravity", SourceScope: "antigravity-install:cli:",
			SourceKey: "antigravity:install:cli:missing", PermissionState: "not_found",
			Metadata: map[string]any{"surface": "cli", "install_evidence": true},
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000602", AssetType: inventory.AssetTypePrompt,
			Name: "GEMINI.md", AgentProduct: "antigravity", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: host, AgentProduct: "antigravity", SourceScope: "antigravity-project:workspace:/work",
			SourceKey: "antigravity:gemini", PermissionState: "observed",
			Metadata: map[string]any{"candidate": true, "loaded": false},
		})
	seedInventoryObservation(t, store, ctx, orgID,
		inventory.Asset{ID: "00000000-0000-4000-8000-000000000603", AssetType: inventory.AssetTypeAgent,
			Name: "Claude Code", AgentProduct: "claude-code", Observed: true},
		inventory.EndpointAssetObservation{
			EndpointID: host, AgentProduct: "claude-code", SourceScope: "install:/home",
			SourceKey: "claude:cli", PermissionState: "observed",
		})

	projectRollups(t, store, ctx)
	products, err := store.observedAgentProducts(ctx, orgID)
	if err != nil {
		t.Fatalf("observedAgentProducts: %v", err)
	}
	if !reflect.DeepEqual(products, []string{"claude-code"}) {
		t.Fatalf("AgentProducts = %v，未安装产品的占位与候选提示词不应入选", products)
	}

	stats, err := store.OrgInventoryStats(ctx, orgID)
	if err != nil {
		t.Fatalf("OrgInventoryStats: %v", err)
	}
	if !reflect.DeepEqual(stats.AgentProducts, []string{"claude-code"}) {
		t.Fatalf("stats.AgentProducts = %v，期望仅 claude-code", stats.AgentProducts)
	}
}
