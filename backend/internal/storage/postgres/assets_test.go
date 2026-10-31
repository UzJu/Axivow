package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestSkillArchiveHashAndBytesRoundTrip(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	archive := []byte("fake-gzip-archive-bytes")
	sum := sha256.Sum256(archive)
	sha := hex.EncodeToString(sum[:])

	if exists, err := store.SkillContentExists(ctx, orgID, sha); err != nil || exists {
		t.Fatalf("初始存在性 = %v, err = %v", exists, err)
	}

	content := inventory.SkillContent{SHA256: sha, Archive: archive, Manifest: []byte(`{"files":[]}`), ByteSize: int64(len(archive))}
	if err := store.StoreSkillContent(ctx, orgID, content); err != nil {
		t.Fatalf("StoreSkillContent: %v", err)
	}
	// Idempotent: a second store of the same hash does not create a duplicate.
	if err := store.StoreSkillContent(ctx, orgID, content); err != nil {
		t.Fatalf("重复 StoreSkillContent: %v", err)
	}

	got, err := store.GetSkillContent(ctx, orgID, sha)
	if err != nil {
		t.Fatalf("GetSkillContent: %v", err)
	}
	if !bytes.Equal(got.Archive, archive) {
		t.Fatal("archive 字节与原文不一致")
	}
	if got.ByteSize != int64(len(archive)) {
		t.Fatalf("byte_size = %d，期望 %d", got.ByteSize, len(archive))
	}
	if got.SHA256 != sha {
		t.Fatal("sha256 不一致")
	}
}

func TestAssetSnapshotIdempotencyAndTombstone(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "asset-test-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	asset := inventory.Asset{ID: "00000000-0000-4000-8000-00000000000b", AssetType: inventory.AssetTypeSkill, Name: "skill-1", Observed: true}
	version := inventory.AssetVersion{Version: "1.0", ContentHash: "hash-1", ContentState: "pending_upload", ByteSize: 10}
	obs := inventory.EndpointAssetObservation{
		EndpointID: endpoint.ID, SourceScope: "user-settings", SourceKey: "skill-1",
		SourcePath: "/path/1", PermissionState: "observed",
		Metadata: map[string]any{"surface": "cli", "install_path": "/usr/local/bin/claude"},
	}

	// Idempotent: upserting the same observation twice yields one row.
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
		t.Fatalf("UpsertAssetObservation: %v", err)
	}
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
		t.Fatalf("重复 UpsertAssetObservation: %v", err)
	}

	observations, err := store.GetAssetObservations(ctx, orgID, asset.ID)
	if err != nil {
		t.Fatalf("GetAssetObservations: %v", err)
	}
	if len(observations) != 1 {
		t.Fatalf("观测数 = %d，期望 1", len(observations))
	}
	if observations[0].Metadata["surface"] != "cli" {
		t.Fatalf("metadata 未持久化: %+v", observations[0].Metadata)
	}
	if observations[0].Metadata["install_path"] != "/usr/local/bin/claude" {
		t.Fatalf("install_path 未持久化: %+v", observations[0].Metadata)
	}

	// A second observation with a different source key.
	obs2 := obs
	obs2.SourceKey = "skill-2"
	obs2.SourcePath = "/path/2"
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs2); err != nil {
		t.Fatalf("UpsertAssetObservation(obs2): %v", err)
	}

	// A complete scan that only saw skill-1 tombstones skill-2.
	if err := store.TombstoneAbsentObservations(ctx, orgID, endpoint.ID, "", "user-settings", []string{"skill-1"}); err != nil {
		t.Fatalf("TombstoneAbsentObservations: %v", err)
	}

	observations, _ = store.GetAssetObservations(ctx, orgID, asset.ID)
	states := map[string]string{}
	for _, o := range observations {
		states[o.SourceKey] = o.State
	}
	if states["skill-1"] != "observed" {
		t.Fatalf("skill-1 状态 = %q，期望 observed", states["skill-1"])
	}
	if states["skill-2"] != "removed" {
		t.Fatalf("skill-2 状态 = %q，期望 removed", states["skill-2"])
	}

	// The endpoint detail view lists only currently observed assets.
	endpointAssets, err := store.EndpointAssets(ctx, orgID, endpoint.ID, "")
	if err != nil {
		t.Fatalf("EndpointAssets: %v", err)
	}
	if len(endpointAssets) != 1 {
		t.Fatalf("EndpointAssets = %d，期望 1 条 observed 资产", len(endpointAssets))
	}
	if endpointAssets[0].Name != "skill-1" || endpointAssets[0].Metadata["surface"] != "cli" {
		t.Fatalf("EndpointAssets[0] = %+v", endpointAssets[0])
	}
}

func TestEndpointAssetsSplitsPositiveObservationsFromCoverage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "asset-coverage-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	fixtures := []struct {
		assetID, name, scope, key, permission, version, hash string
	}{
		{"00000000-0000-4000-8000-00000000000c", "skill-ok", "user-settings", "skill-ok", "observed", "1.0", "hash-ok"},
		{"00000000-0000-4000-8000-00000000000d", "skill-empty-permission", "user-settings", "skill-empty-permission", "", "2.0", "hash-empty-permission"},
		{"00000000-0000-4000-8000-00000000000e", "skill-missing", "user-settings", "skill-missing", "not_found", "", ""},
		{"00000000-0000-4000-8000-00000000000f", "skill-unsupported", "workspace", "skill-unsupported", "unsupported", "", ""},
		{"00000000-0000-4000-8000-000000000010", "skill-denied", "workspace", "skill-denied", "permission_denied", "", ""},
		{"00000000-0000-4000-8000-000000000011", "skill-removed", "vanished-scope", "skill-removed", "observed", "", ""},
	}
	for _, fx := range fixtures {
		asset := inventory.Asset{ID: fx.assetID, AssetType: inventory.AssetTypeSkill, Name: fx.name, Observed: true}
		version := inventory.AssetVersion{Version: fx.version, ContentHash: fx.hash, ContentState: "pending_upload"}
		obs := inventory.EndpointAssetObservation{
			EndpointID: endpoint.ID, SourceScope: fx.scope, SourceKey: fx.key,
			SourcePath: "/path/" + fx.name, PermissionState: fx.permission,
			Metadata: map[string]any{"fixture": fx.name},
		}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
			t.Fatalf("UpsertAssetObservation(%s): %v", fx.name, err)
		}
	}

	// Remove an entire scope that is absent from the next complete snapshot.
	// An empty key slice is what handleAssetSnapshot passes for vanished scopes.
	if err := store.TombstoneAbsentObservations(ctx, orgID, endpoint.ID, "", "vanished-scope", []string{}); err != nil {
		t.Fatalf("TombstoneAbsentObservations(vanished scope): %v", err)
	}

	// EndpointAssets must contain only positive identifications and keep the
	// deterministic asset_type/name ordering plus version metadata.
	assets, err := store.EndpointAssets(ctx, orgID, endpoint.ID, "")
	if err != nil {
		t.Fatalf("EndpointAssets: %v", err)
	}
	var assetNames []string
	for _, a := range assets {
		assetNames = append(assetNames, a.Name)
	}
	if len(assetNames) != 2 || assetNames[0] != "skill-empty-permission" || assetNames[1] != "skill-ok" {
		t.Fatalf("EndpointAssets 名称 = %v，期望 [skill-empty-permission skill-ok]", assetNames)
	}
	for _, a := range assets {
		if a.State != "observed" {
			t.Fatalf("EndpointAssets 包含非 observed 行: %+v", a)
		}
		switch a.Name {
		case "skill-ok":
			if a.Version != "1.0" || a.ContentHash != "hash-ok" {
				t.Fatalf("skill-ok version/hash = (%q, %q)", a.Version, a.ContentHash)
			}
		case "skill-empty-permission":
			if a.PermissionState != "" {
				t.Fatalf("skill-empty-permission permission_state = %q", a.PermissionState)
			}
		}
		if a.Metadata["fixture"] != a.Name {
			t.Fatalf("%s metadata 未保留: %+v", a.Name, a.Metadata)
		}
	}

	// Coverage carries only current gaps; the tombstoned scope is history and
	// is not part of the host's present view.
	coverage, err := store.EndpointCoverage(ctx, orgID, endpoint.ID, "")
	if err != nil {
		t.Fatalf("EndpointCoverage: %v", err)
	}
	want := []struct {
		name, permission, state string
	}{
		{"skill-denied", "permission_denied", "observed"},
		{"skill-missing", "not_found", "observed"},
		{"skill-unsupported", "unsupported", "observed"},
	}
	if len(coverage) != len(want) {
		t.Fatalf("coverage = %d 条，期望 %d: %+v", len(coverage), len(want), coverage)
	}
	for i, w := range want {
		got := coverage[i]
		if got.Name != w.name || got.PermissionState != w.permission || got.State != w.state {
			t.Fatalf("coverage[%d] = (%q, %q, %q)，期望 (%q, %q, %q)",
				i, got.Name, got.PermissionState, got.State, w.name, w.permission, w.state)
		}
		if got.Metadata["fixture"] != got.Name {
			t.Fatalf("coverage %s metadata 未保留: %+v", got.Name, got.Metadata)
		}
	}

	// Removed-only scopes are no longer observed, so a later complete snapshot
	// does not need to tombstone them again.
	scopes, err := store.ObservedScopes(ctx, orgID, endpoint.ID, "")
	if err != nil {
		t.Fatalf("ObservedScopes: %v", err)
	}
	scopeSet := map[string]bool{}
	for _, s := range scopes {
		scopeSet[s] = true
	}
	if scopeSet["vanished-scope"] {
		t.Fatalf("已全部 removed 的 scope 不应出现在 ObservedScopes: %v", scopes)
	}
	if !scopeSet["user-settings"] || !scopeSet["workspace"] {
		t.Fatalf("ObservedScopes = %v，期望包含 user-settings 与 workspace", scopes)
	}
}

// TestAssetProductsIsolateTombstones proves that the same (source_scope,
// source_key) can coexist for two products and that a complete snapshot's
// tombstone for one product leaves the other product's observation intact.
func TestAssetProductsIsolateTombstones(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "multi-product-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	products := []struct {
		product, assetID, name, hash string
	}{
		{"claude-code", "00000000-0000-4000-8000-000000000020", "Claude Skill", "hash-claude"},
		{"codex", "00000000-0000-4000-8000-000000000021", "Codex Skill", "hash-codex"},
	}
	for _, p := range products {
		asset := inventory.Asset{ID: p.assetID, AssetType: inventory.AssetTypeSkill, Name: p.name, AgentProduct: p.product, Observed: true}
		version := inventory.AssetVersion{Version: "1.0", ContentHash: p.hash, ContentState: "pending_upload"}
		obs := inventory.EndpointAssetObservation{
			EndpointID: endpoint.ID, AgentProduct: p.product,
			SourceScope: "user-settings", SourceKey: "skill-shared",
			PermissionState: "observed",
			Metadata:        map[string]any{"agent_product": p.product},
		}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
			t.Fatalf("UpsertAssetObservation(%s): %v", p.product, err)
		}
	}

	// Both products own one observation at the same scope/key.
	for _, p := range products {
		observations, err := store.GetAssetObservations(ctx, orgID, p.assetID)
		if err != nil {
			t.Fatalf("GetAssetObservations(%s): %v", p.product, err)
		}
		if len(observations) != 1 || observations[0].AgentProduct != p.product {
			t.Fatalf("%s 观测 = %+v，期望 1 条且产品为 %s", p.product, observations, p.product)
		}
	}

	// A complete Claude Code snapshot no longer sees the scope and tombstones
	// it; the Codex observation at the same scope/key must stay observed.
	if err := store.TombstoneAbsentObservations(ctx, orgID, endpoint.ID, "claude-code", "user-settings", []string{}); err != nil {
		t.Fatalf("TombstoneAbsentObservations: %v", err)
	}
	codexObs, err := store.GetAssetObservations(ctx, orgID, products[1].assetID)
	if err != nil {
		t.Fatalf("GetAssetObservations(codex): %v", err)
	}
	if len(codexObs) != 1 || codexObs[0].State != "observed" {
		t.Fatalf("codex 观测被误删: %+v", codexObs)
	}
	claudeObs, _ := store.GetAssetObservations(ctx, orgID, products[0].assetID)
	if len(claudeObs) != 1 || claudeObs[0].State != "removed" {
		t.Fatalf("claude-code 观测应被移除: %+v", claudeObs)
	}

	// Scopes are product-scoped: claude-code has no observed scope left while
	// codex still reports user-settings. The legacy empty product sees both.
	scopes, err := store.ObservedScopes(ctx, orgID, endpoint.ID, "claude-code")
	if err != nil {
		t.Fatalf("ObservedScopes(claude-code): %v", err)
	}
	if len(scopes) != 0 {
		t.Fatalf("claude-code scopes = %v，期望空", scopes)
	}
	scopes, err = store.ObservedScopes(ctx, orgID, endpoint.ID, "codex")
	if err != nil || len(scopes) != 1 || scopes[0] != "user-settings" {
		t.Fatalf("codex scopes = %v, err = %v", scopes, err)
	}

	assets, err := store.EndpointAssets(ctx, orgID, endpoint.ID, "codex")
	if err != nil || len(assets) != 1 || assets[0].Name != "Codex Skill" || assets[0].AgentProduct != "codex" {
		t.Fatalf("EndpointAssets(codex) = %+v, err = %v", assets, err)
	}
	assets, err = store.EndpointAssets(ctx, orgID, endpoint.ID, "claude-code")
	if err != nil || len(assets) != 0 {
		t.Fatalf("EndpointAssets(claude-code) = %+v, err = %v", assets, err)
	}
}

// TestAssetSameIDAcrossProductsKeepsFirstOwner ensures a second product's
// observation of the same derived asset ID cannot rename or re-own the row.
func TestAssetSameIDAcrossProductsKeepsFirstOwner(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "same-id-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	const assetID = "00000000-0000-4000-8000-000000000022"
	for _, p := range []struct{ product, name string }{
		{"claude-code", "Claude Code"},
		{"codex", "Codex"},
	} {
		asset := inventory.Asset{ID: assetID, AssetType: inventory.AssetTypeAgent, Name: p.name, AgentProduct: p.product, Observed: true}
		version := inventory.AssetVersion{Version: "1.0", ContentHash: "shared-hash", ContentState: "pending_upload"}
		obs := inventory.EndpointAssetObservation{
			EndpointID: endpoint.ID, AgentProduct: p.product,
			SourceScope: "user-settings", SourceKey: "agent:" + p.product,
			PermissionState: "observed",
		}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
			t.Fatalf("UpsertAssetObservation(%s): %v", p.product, err)
		}
	}
	asset, err := store.GetAsset(ctx, orgID, assetID)
	if err != nil {
		t.Fatalf("GetAsset: %v", err)
	}
	if asset.AgentProduct != "claude-code" || asset.Name != "Claude Code" {
		t.Fatalf("资产行 = (%q, %q)，期望保留首个产品归属", asset.AgentProduct, asset.Name)
	}
	observations, err := store.GetAssetObservations(ctx, orgID, assetID)
	if err != nil || len(observations) != 2 {
		t.Fatalf("观测数 = %d, err = %v，期望两个产品各自一条", len(observations), err)
	}

	// /assets filters use observations, so the shared asset matches both
	// products and the endpoint.
	for _, filter := range []inventory.AssetFilter{
		{AgentProduct: "codex"},
		{EndpointID: endpoint.ID},
		{AgentProduct: "claude-code", EndpointID: endpoint.ID},
	} {
		got, _, err := store.ListAssets(ctx, orgID, "", 10, filter)
		if err != nil {
			t.Fatalf("ListAssets(%+v): %v", filter, err)
		}
		if len(got) != 1 || got[0].ID != assetID {
			t.Fatalf("ListAssets(%+v) = %+v", filter, got)
		}
	}
	got, _, err := store.ListAssets(ctx, orgID, "", 10, inventory.AssetFilter{AgentProduct: "hermes"})
	if err != nil || len(got) != 0 {
		t.Fatalf("ListAssets(hermes) = %+v, err = %v", got, err)
	}
}

// TestEndpointProductsAggregate covers the inventory summary: positive assets
// and coverage gaps are counted per product, and product-less observations are
// excluded because their ownership is unknown.
func TestEndpointProductsAggregate(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "product-summary-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	fixtures := []struct {
		product, assetID, scope, key, permission string
		metadata                                 map[string]any
	}{
		{"claude-code", "00000000-0000-4000-8000-000000000030", "user-settings", "skill-ok", "observed", map[string]any{"product_version": "2.1.0", "adapter_version": "1.2.0"}},
		{"claude-code", "00000000-0000-4000-8000-000000000031", "workspace", "skill-missing", "not_found", map[string]any{"product_version": "2.1.0", "adapter_version": "1.2.0"}},
		{"codex", "00000000-0000-4000-8000-000000000032", "user-settings", "skill-codex", "observed", map[string]any{"product_version": "0.9.0", "adapter_version": "0.3.0"}},
		{"", "00000000-0000-4000-8000-000000000033", "legacy", "skill-legacy", "observed", nil},
	}
	for _, fx := range fixtures {
		asset := inventory.Asset{ID: fx.assetID, AssetType: inventory.AssetTypeSkill, Name: fx.key, AgentProduct: fx.product, Observed: true}
		version := inventory.AssetVersion{Version: "1.0", ContentHash: "hash-" + fx.key, ContentState: "pending_upload"}
		obs := inventory.EndpointAssetObservation{
			EndpointID: endpoint.ID, AgentProduct: fx.product,
			SourceScope: fx.scope, SourceKey: fx.key, PermissionState: fx.permission,
			Metadata: fx.metadata,
		}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
			t.Fatalf("UpsertAssetObservation(%s): %v", fx.key, err)
		}
	}

	products, err := store.EndpointProducts(ctx, orgID, endpoint.ID)
	if err != nil {
		t.Fatalf("EndpointProducts: %v", err)
	}
	if len(products) != 2 {
		t.Fatalf("products = %+v，期望两个产品（无产品标记项被排除）", products)
	}
	want := map[string]inventory.EndpointProduct{
		"claude-code": {AgentProduct: "claude-code", ProductVersion: "2.1.0", AdapterVersion: "1.2.0", AssetCount: 1, CoverageCount: 1},
		"codex":       {AgentProduct: "codex", ProductVersion: "0.9.0", AdapterVersion: "0.3.0", AssetCount: 1, CoverageCount: 0},
	}
	for _, p := range products {
		if p != want[p.AgentProduct] {
			t.Fatalf("product = %+v，期望 %+v", p, want[p.AgentProduct])
		}
	}
}
