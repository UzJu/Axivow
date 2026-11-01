package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestListMCPToolsAggregatesHashesAndIsolatesOrganizations(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-000000000001"
	orgB := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgA, "org-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-b", "admin-b")

	epA1, err := store.CreateEndpoint(ctx, orgA, inventory.Endpoint{
		Hostname: "mcp-tool-a1", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(a1): %v", err)
	}
	epA2, err := store.CreateEndpoint(ctx, orgA, inventory.Endpoint{
		Hostname: "mcp-tool-a2", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(a2): %v", err)
	}
	epB, err := store.CreateEndpoint(ctx, orgB, inventory.Endpoint{
		Hostname: "mcp-tool-b1", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(b1): %v", err)
	}

	toolAssetID := "00000000-0000-4000-8000-000000000101"
	toolAsset := inventory.Asset{ID: toolAssetID, AssetType: inventory.AssetTypeMCPTool, Name: "filesystem/read_file", AgentProduct: "claude-code", Observed: true}
	toolMeta := func(truncated, deferred bool) map[string]any {
		return map[string]any{
			"server": "filesystem", "tool": "read_file", "scope": "model_visible",
			"hash_version": "mcp-tool-v1", "truncated": truncated, "is_deferred": deferred,
		}
	}
	baseObs := func(endpointID, key string) inventory.EndpointAssetObservation {
		return inventory.EndpointAssetObservation{
			EndpointID: endpointID, AgentProduct: "claude-code",
			SourceScope: "mcp:filesystem", SourceKey: key, PermissionState: "observed",
		}
	}
	v1 := inventory.AssetVersion{Version: "v1", ContentHash: "hash-a", SourceHash: "src-a", ContentState: "not_applicable"}
	obs1 := baseObs(epA1.ID, "filesystem/read_file")
	obs1.Metadata = toolMeta(true, false)
	if err := store.UpsertAssetObservation(ctx, orgA, toolAsset, v1, obs1); err != nil {
		t.Fatalf("UpsertAssetObservation(v1): %v", err)
	}
	// A second endpoint reports the same tool with a different description
	// hash; this is the cross-endpoint drift the query has to expose.
	v2 := inventory.AssetVersion{Version: "v2", ContentHash: "hash-b", SourceHash: "src-b", ContentState: "not_applicable"}
	obs2 := baseObs(epA2.ID, "filesystem/read_file")
	obs2.Metadata = toolMeta(false, true)
	if err := store.UpsertAssetObservation(ctx, orgA, toolAsset, v2, obs2); err != nil {
		t.Fatalf("UpsertAssetObservation(v2): %v", err)
	}
	// The two description hashes are two immutable versions of the same tool
	// asset, not an overwrite.
	versions, err := store.GetAssetVersions(ctx, orgA, toolAssetID)
	if err != nil {
		t.Fatalf("GetAssetVersions: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("版本数 = %d，期望 2: %+v", len(versions), versions)
	}
	versionHashes := map[string]bool{}
	for _, version := range versions {
		versionHashes[version.ContentHash] = true
		if version.SourceHash == "" {
			t.Fatalf("source_hash 未持久化: %+v", version)
		}
	}
	if !versionHashes["hash-a"] || !versionHashes["hash-b"] {
		t.Fatalf("版本哈希 = %v，期望 hash-a 与 hash-b", versionHashes)
	}

	// A different asset type with similar metadata must never enter the tool
	// catalogue.
	serverAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000102", AssetType: inventory.AssetTypeMCPServer, Name: "filesystem", Observed: true}
	if err := store.UpsertAssetObservation(ctx, orgA, serverAsset,
		inventory.AssetVersion{Version: "s1", ContentHash: "server-hash"},
		baseObs(epA1.ID, "server:filesystem")); err != nil {
		t.Fatalf("UpsertAssetObservation(server): %v", err)
	}

	// Another organization uses the same server/tool names with its own hash.
	orgBTool := inventory.Asset{ID: "00000000-0000-4000-8000-000000000201", AssetType: inventory.AssetTypeMCPTool, Name: "filesystem/read_file", AgentProduct: "claude-code", Observed: true}
	if err := store.UpsertAssetObservation(ctx, orgB, orgBTool,
		inventory.AssetVersion{Version: "v9", ContentHash: "hash-c", SourceHash: "src-c", ContentState: "not_applicable"},
		inventory.EndpointAssetObservation{
			EndpointID: epB.ID, AgentProduct: "claude-code",
			SourceScope: "mcp:filesystem", SourceKey: "filesystem/read_file",
			PermissionState: "observed", Metadata: toolMeta(false, false),
		}); err != nil {
		t.Fatalf("UpsertAssetObservation(orgB): %v", err)
	}

	items, total, err := store.ListMCPTools(ctx, orgA, inventory.MCPToolFilter{}, 50, 0)
	if err != nil {
		t.Fatalf("ListMCPTools: %v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("total/items = %d/%d，期望 1/1: %+v", total, len(items), items)
	}
	item := items[0]
	if item.Server != "filesystem" || item.Tool != "read_file" || item.Scope != "model_visible" {
		t.Fatalf("分组键 = %s/%s/%s", item.Server, item.Tool, item.Scope)
	}
	if item.EndpointCount != 2 || item.ProductCount != 1 {
		t.Fatalf("endpoint/product = %d/%d", item.EndpointCount, item.ProductCount)
	}
	if len(item.Products) != 1 || item.Products[0] != "claude-code" {
		t.Fatalf("products = %v", item.Products)
	}
	if item.HashVersion != "mcp-tool-v1" {
		t.Fatalf("hash_version = %q", item.HashVersion)
	}
	if !item.Truncated || !item.Deferred {
		t.Fatalf("truncated/deferred = %v/%v，期望 true/true", item.Truncated, item.Deferred)
	}
	if item.ChangedAt == nil {
		t.Fatal("changed_at 不应为空")
	}
	if len(item.HashVariants) != 2 || !item.Drift {
		t.Fatalf("hash variants = %+v，drift = %v，期望 2 个且 drift", item.HashVariants, item.Drift)
	}
	hashes := map[string]bool{}
	for _, variant := range item.HashVariants {
		hashes[variant.Hash] = true
		if variant.EndpointCount != 1 || len(variant.Endpoints) != 1 {
			t.Fatalf("variant = %+v", variant)
		}
	}
	if !hashes["hash-a"] || !hashes["hash-b"] {
		t.Fatalf("variants = %+v，期望 hash-a 与 hash-b", item.HashVariants)
	}
	if item.Hash == item.PreviousHash || item.PreviousHash == "" {
		t.Fatalf("hash/previous = %q/%q，期望不同且都有值", item.Hash, item.PreviousHash)
	}
	if !item.Changed {
		t.Fatal("changed 应为 true")
	}

	// Endpoint-scoped comparison only sees that endpoint's hash.
	scoped, scopedTotal, err := store.ListMCPTools(ctx, orgA, inventory.MCPToolFilter{EndpointID: epA1.ID}, 50, 0)
	if err != nil {
		t.Fatalf("ListMCPTools(endpoint): %v", err)
	}
	if scopedTotal != 1 || len(scoped) != 1 {
		t.Fatalf("endpoint 过滤 total/items = %d/%d", scopedTotal, len(scoped))
	}
	if scoped[0].EndpointCount != 1 || len(scoped[0].HashVariants) != 1 || scoped[0].Drift {
		t.Fatalf("endpoint 过滤后 = %+v", scoped[0])
	}

	// Exact group filters narrow the same catalogue.
	for _, filter := range []inventory.MCPToolFilter{
		{Server: "filesystem"},
		{Tool: "read_file"},
		{Scope: "model_visible"},
		{Query: "read_file"},
		{EndpointHostname: "mcp-tool-a2"},
	} {
		got, gotTotal, err := store.ListMCPTools(ctx, orgA, filter, 50, 0)
		if err != nil {
			t.Fatalf("ListMCPTools(%+v): %v", filter, err)
		}
		if gotTotal != 1 || len(got) != 1 {
			t.Fatalf("filter %+v total/items = %d/%d", filter, gotTotal, len(got))
		}
	}
	empty, emptyTotal, err := store.ListMCPTools(ctx, orgA, inventory.MCPToolFilter{Server: "missing"}, 50, 0)
	if err != nil {
		t.Fatalf("ListMCPTools(missing): %v", err)
	}
	if emptyTotal != 0 || len(empty) != 0 {
		t.Fatalf("missing server = %d/%d", emptyTotal, len(empty))
	}

	// Organization isolation: org B only sees its own hash.
	orgBItems, orgBTotal, err := store.ListMCPTools(ctx, orgB, inventory.MCPToolFilter{}, 50, 0)
	if err != nil {
		t.Fatalf("ListMCPTools(orgB): %v", err)
	}
	if orgBTotal != 1 || len(orgBItems) != 1 {
		t.Fatalf("orgB total/items = %d/%d", orgBTotal, len(orgBItems))
	}
	if orgBItems[0].Hash != "hash-c" || orgBItems[0].EndpointCount != 1 || len(orgBItems[0].HashVariants) != 1 {
		t.Fatalf("orgB item = %+v", orgBItems[0])
	}
}
