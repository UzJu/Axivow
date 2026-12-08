package agentgrpc

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"google.golang.org/protobuf/types/known/structpb"
)

// fakeAssetStore records asset observations so the snapshot mapping can be
// asserted without a database.
type fakeAssetStore struct {
	inventory.AssetStore
	upserts                 []assetUpsert
	tombstones              []tombstoneCall
	observedScopes          []string
	observedScopesByProduct map[string][]string
	observedProducts        []string
}

type assetUpsert struct {
	asset   inventory.Asset
	version inventory.AssetVersion
	obs     inventory.EndpointAssetObservation
}

type tombstoneCall struct {
	product string
	scope   string
	keys    []string
}

func (f *fakeAssetStore) UpsertAssetObservation(_ context.Context, _ string, a inventory.Asset, v inventory.AssetVersion, o inventory.EndpointAssetObservation) error {
	f.upserts = append(f.upserts, assetUpsert{asset: a, version: v, obs: o})
	return nil
}

func (f *fakeAssetStore) TombstoneAbsentObservations(_ context.Context, _, _, product, scope string, keys []string) error {
	f.tombstones = append(f.tombstones, tombstoneCall{product: product, scope: scope, keys: keys})
	return nil
}

func (f *fakeAssetStore) ObservedScopes(_ context.Context, _, _, product string) ([]string, error) {
	f.observedProducts = append(f.observedProducts, product)
	if f.observedScopesByProduct != nil {
		if product == "" {
			// The real store drops the product predicate for an empty product,
			// so it returns the scopes of every product.
			all := make([]string, 0)
			for _, scopes := range f.observedScopesByProduct {
				all = append(all, scopes...)
			}
			sort.Strings(all)
			return all, nil
		}
		return append([]string(nil), f.observedScopesByProduct[product]...), nil
	}
	return append([]string(nil), f.observedScopes...), nil
}

// tombstonesByScope indexes the recorded tombstone calls by scope. It assumes
// a single product, which is true for the legacy-compatibility tests.
func (f *fakeAssetStore) tombstonesByScope() map[string]tombstoneCall {
	out := make(map[string]tombstoneCall, len(f.tombstones))
	for _, call := range f.tombstones {
		out[call.scope] = call
	}
	return out
}

// TestAssetSnapshotSkipsCandidatesForAbsentProduct 证明仅含 candidate/loaded=false
// 的静态文件不能把未安装的产品变成产品；同一候选在安装资产存在时照常入库。
func TestAssetSnapshotSkipsCandidatesForAbsentProduct(t *testing.T) {
	metaCandidate, _ := structpb.NewStruct(map[string]any{
		"kind": "instruction", "candidate": true, "loaded": false,
	})
	candidate := &agentv1.AssetItem{
		AssetId: "p1", AssetType: agentv1.AssetType_ASSET_TYPE_PROMPT,
		SourceScope: "deepseek-harness-instructions:/work",
		SourceKey:   "deepseek-harness:instruction:/work/CLAUDE.md",
		Metadata:    metaCandidate,
	}
	snap := &agentv1.AssetSnapshot{
		ScanId: "scan-dsh", AgentProduct: "deepseek-harness", SourceScope: "deepseek-harness",
		Complete: true, ObservedAtUnixNano: time.Now().UnixNano(),
		Items: []*agentv1.AssetItem{candidate},
	}
	store := &fakeAssetStore{observedScopesByProduct: map[string][]string{
		"deepseek-harness": {"deepseek-harness-instructions:/work"},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 0 {
		t.Fatalf("未安装产品的候选资产不应入库: %+v", store.upserts)
	}
	if len(store.tombstones) == 0 || store.tombstones[0].scope != "deepseek-harness-instructions:/work" {
		t.Fatalf("应回收候选 scope 的旧观测: %+v", store.tombstones)
	}

	// 同一候选在安装资产存在时必须保留。
	install := &agentv1.AssetItem{
		AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_AGENT,
		SourceScope: "deepseek-harness-install:/home", SourceKey: "deepseek-harness:install:cli",
		AgentProduct: "deepseek-harness",
	}
	snap.Items = []*agentv1.AssetItem{install, candidate}
	store = &fakeAssetStore{}
	srv = NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot(installed): %v", err)
	}
	if len(store.upserts) != 2 {
		t.Fatalf("安装资产存在时候选应保留，upserts = %d", len(store.upserts))
	}
}

func TestAssetSnapshotStoresMetadataAndFriendlyNames(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	observed := time.Date(2026, 12, 4, 17, 50, 49, 0, time.UTC)
	metaAgent, _ := structpb.NewStruct(map[string]any{
		"surface": "cli", "install_path": "/Users/alice/.local/bin/claude",
		"canonical_install_path": "/opt/claude/bin/claude", "identity_source": "claude-npm-manifest", "version_source": "claude-npm-manifest",
	})
	metaPlugin, _ := structpb.NewStruct(map[string]any{
		"plugin": "foo", "version": "1.2.3", "components": 4,
	})
	snap := &agentv1.AssetSnapshot{
		ScanId:             "scan-1",
		SourceScope:        "claude-code",
		Complete:           true,
		ObservedAtUnixNano: time.Now().UnixNano(),
		Items: []*agentv1.AssetItem{
			{
				ObservedAtUnixNano: observed.UnixNano(),
				AssetId:            "a1", AssetType: agentv1.AssetType_ASSET_TYPE_AGENT,
				Version: "2.1.0", SourceScope: "install:/Users/alice",
				SourceKey: "claude:cli", Metadata: metaAgent,
				AgentProduct: "claude-code", ProductVersion: "2.1.0", AdapterVersion: "1.0.0",
			},
			{
				AssetId: "a2", AssetType: agentv1.AssetType_ASSET_TYPE_PLUGIN,
				SourceScope: "user-plugins:/Users/alice",
				SourceKey:   "plugin:foo", Metadata: metaPlugin,
			},
		},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 2 {
		t.Fatalf("upserts = %d，期望 2", len(store.upserts))
	}
	if got := store.upserts[0].asset.Name; got != "Claude Code" {
		t.Fatalf("agent 显示名 = %q", got)
	}
	if got := store.upserts[0].asset.AgentProduct; got != "claude-code" {
		t.Fatalf("agent 资产产品 = %q", got)
	}
	if got := store.upserts[0].obs.AgentProduct; got != "claude-code" {
		t.Fatalf("agent 观测产品 = %q", got)
	}
	if got := store.upserts[0].version.Version; got != "2.1.0" {
		t.Fatalf("agent 版本 = %q", got)
	}
	for key, want := range map[string]string{"agent_product": "claude-code", "product_version": "2.1.0", "adapter_version": "1.0.0", "canonical_install_path": "/opt/claude/bin/claude", "identity_source": "claude-npm-manifest", "version_source": "claude-npm-manifest", "install_observed_at": observed.Format(time.RFC3339Nano)} {
		if got := store.upserts[0].obs.Metadata[key]; got != want {
			t.Fatalf("%s = %v, want %s", key, got, want)
		}
	}
	if got := store.upserts[0].obs.Metadata["install_path"]; got != "/Users/alice/.local/bin/claude" {
		t.Fatalf("install_path = %v", got)
	}
	if got := store.upserts[1].asset.Name; got != "foo" {
		t.Fatalf("plugin 显示名 = %q", got)
	}
	if got := store.upserts[1].obs.Metadata["version"]; got != "1.2.3" {
		t.Fatalf("plugin metadata version = %v", got)
	}
	if len(store.tombstones) != 2 {
		t.Fatalf("完整扫描应按 scope tombstone，得到 %v", store.tombstones)
	}
}

func TestCompleteAssetSnapshotTombstonesVanishedScopes(t *testing.T) {
	store := &fakeAssetStore{observedScopes: []string{
		"install:/Users/alice",
		"user-plugins:/Users/alice",
		"workspace:/Users/Shared",
	}}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		Complete: true,
		Items: []*agentv1.AssetItem{{
			AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_AGENT,
			SourceScope: "install:/Users/alice", SourceKey: "claude:cli",
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}

	calls := store.tombstonesByScope()
	present, ok := calls["install:/Users/alice"]
	if !ok {
		t.Fatalf("本次出现的 scope 应墓碑，得到 %v", store.tombstones)
	}
	if len(present.keys) != 1 || present.keys[0] != "claude:cli" {
		t.Fatalf("出现的 scope 墓碑键 = %v，期望 [claude:cli]", present.keys)
	}

	// Scopes that were observed before but are absent from this complete
	// snapshot must be tombstoned with an empty (non-nil) key slice.
	for _, scope := range []string{"user-plugins:/Users/alice", "workspace:/Users/Shared"} {
		call, ok := calls[scope]
		if !ok {
			t.Fatalf("消失的 scope %q 未被墓碑，得到 %v", scope, store.tombstones)
		}
		if call.keys == nil {
			t.Fatalf("消失的 scope %q 应传空切片而不是 nil", scope)
		}
		if len(call.keys) != 0 {
			t.Fatalf("消失的 scope %q 墓碑键 = %v，期望空", scope, call.keys)
		}
	}
	if len(store.tombstones) != 3 {
		t.Fatalf("tombstone 调用数 = %d，期望 3", len(store.tombstones))
	}
}

func TestPartialAssetSnapshotDoesNotTombstoneVanishedScopes(t *testing.T) {
	store := &fakeAssetStore{observedScopes: []string{"workspace:/Users/Shared"}}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		Complete: false,
		Items: []*agentv1.AssetItem{{
			AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_AGENT,
			SourceScope: "install:/Users/alice", SourceKey: "claude:cli",
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.tombstones) != 0 {
		t.Fatalf("部分快照不得 tombstone，得到 %v", store.tombstones)
	}
}

// A complete snapshot for one product must never retire another product's
// observations, even when they share a source scope.
func TestCompleteAssetSnapshotTombstonesOnlyItsProduct(t *testing.T) {
	store := &fakeAssetStore{observedScopesByProduct: map[string][]string{
		"claude-code": {"user-settings", "legacy-scope"},
		"codex":       {"workspace"},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		AgentProduct: "claude-code",
		Complete:     true,
		Items: []*agentv1.AssetItem{{
			AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
			SourceScope: "user-settings", SourceKey: "skill-1",
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}

	for _, call := range store.tombstones {
		if call.product != "claude-code" {
			t.Fatalf("墓碑越过产品边界: %+v", call)
		}
	}
	if len(store.tombstones) != 2 {
		t.Fatalf("tombstone 调用数 = %d，期望 2（出现与消失的 scope）: %+v", len(store.tombstones), store.tombstones)
	}
	calls := map[string]tombstoneCall{}
	for _, call := range store.tombstones {
		calls[call.scope] = call
	}
	if got := calls["legacy-scope"].keys; got == nil || len(got) != 0 {
		t.Fatalf("消失 scope 的墓碑键 = %v，期望空切片", got)
	}
	for _, product := range store.observedProducts {
		if product != "claude-code" {
			t.Fatalf("ObservedScopes 越过产品边界，查询了 %q", product)
		}
	}
}

// The same (source_scope, source_key) reported by two products must be stored
// as two observations instead of overwriting each other, and an item-level
// product overrides the snapshot product.
func TestAssetSnapshotProductsDoNotOverwriteEachOther(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	for _, product := range []string{"claude-code", "codex"} {
		snap := &agentv1.AssetSnapshot{
			AgentProduct: product,
			SourceScope:  "user-settings",
			Items: []*agentv1.AssetItem{{
				AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
				SourceKey: "skill-1",
			}},
		}
		if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
			t.Fatalf("handleAssetSnapshot(%s): %v", product, err)
		}
	}
	if len(store.upserts) != 2 {
		t.Fatalf("upserts = %d，期望 2", len(store.upserts))
	}
	if store.upserts[0].obs.AgentProduct != "claude-code" || store.upserts[0].asset.AgentProduct != "claude-code" {
		t.Fatalf("第一条观测产品 = %q/%q", store.upserts[0].asset.AgentProduct, store.upserts[0].obs.AgentProduct)
	}
	if store.upserts[1].obs.AgentProduct != "codex" || store.upserts[1].asset.AgentProduct != "codex" {
		t.Fatalf("第二条观测产品 = %q/%q", store.upserts[1].asset.AgentProduct, store.upserts[1].obs.AgentProduct)
	}

	// An item-level product wins over the snapshot-level product.
	store = &fakeAssetStore{}
	srv = NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		AgentProduct: "claude-code",
		Items: []*agentv1.AssetItem{{
			AssetId: "a2", AssetType: agentv1.AssetType_ASSET_TYPE_AGENT,
			SourceKey: "agent:codex", AgentProduct: "codex",
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot(override): %v", err)
	}
	if got := store.upserts[0].asset.AgentProduct; got != "codex" {
		t.Fatalf("item 覆盖后的产品 = %q，期望 codex", got)
	}
	if got := store.upserts[0].obs.Metadata["agent_product"]; got != "codex" {
		t.Fatalf("元数据 agent_product = %v，期望 codex", got)
	}
}

// A short or malformed source hash must not panic the server; the derived
// version identity is truncated to at most 12 characters.
func TestAssetSnapshotDerivesVersionFromSourceHashSafely(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		Complete: true,
		Items: []*agentv1.AssetItem{
			{
				AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
				SourceScope: "user-settings", SourceKey: "skill-short", SourceHash: "x",
			},
			{
				AssetId: "a2", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
				SourceScope: "user-settings", SourceKey: "skill-long",
				SourceHash: "0123456789abcdef",
			},
		},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 2 {
		t.Fatalf("upserts = %d，期望 2", len(store.upserts))
	}
	if got := store.upserts[0].version.Version; got != "x" {
		t.Fatalf("短哈希版本 = %q，期望原样保留", got)
	}
	if got := store.upserts[1].version.Version; got != "0123456789ab" {
		t.Fatalf("长哈希版本 = %q，期望截断到 12 字符", got)
	}
}

// A complete snapshot that leaves the snapshot-level product empty but carries
// item-level products must never retire observations of a product it did not
// report: an empty product query spans every product on the endpoint.
func TestMixedSnapshotWithoutSnapshotProductKeepsOtherProducts(t *testing.T) {
	store := &fakeAssetStore{observedScopesByProduct: map[string][]string{
		"claude-code": {"user-settings"},
		"codex":       {"codex-config"},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		Complete: true,
		Items: []*agentv1.AssetItem{
			{
				AssetId: "a1", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
				SourceScope: "user-settings", SourceKey: "skill-1", AgentProduct: "claude-code",
			},
			{
				AssetId: "a2", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
				SourceScope: "codex-config", SourceKey: "skill-2", AgentProduct: "codex",
			},
		},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	for _, product := range store.observedProducts {
		if product == "" {
			t.Fatalf("不应以空产品查询 scope（会命中端点所有产品）: %v", store.observedProducts)
		}
	}
	for _, call := range store.tombstones {
		if call.product == "" {
			t.Fatalf("不应以空产品墓碑，调用 = %+v", call)
		}
	}
}

func TestAssetDisplayNameUsesProductMapping(t *testing.T) {
	for _, tc := range []struct {
		name    string
		item    *agentv1.AssetItem
		meta    map[string]any
		product string
		want    string
	}{
		{
			name:    "metadata name wins",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_AGENT},
			meta:    map[string]any{"name": "Claude Code CLI"},
			product: "claude-code",
			want:    "Claude Code CLI",
		},
		{
			name:    "claude-code display name",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_AGENT},
			product: "claude-code",
			want:    "Claude Code",
		},
		{
			name:    "codex display name",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_AGENT},
			product: "codex",
			want:    "Codex",
		},
		{
			name:    "openclaw display name",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_AGENT},
			product: "openclaw",
			want:    "OpenClaw",
		},
		{
			name:    "unknown product falls back to source key",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_AGENT, SourceKey: "agent:hermes"},
			product: "hermes",
			want:    "agent:hermes",
		},
		{
			name:    "hook keeps event suffix",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_HOOK, SourceKey: "hook:1"},
			meta:    map[string]any{"event": "PreToolUse"},
			product: "claude-code",
			want:    "Hook: PreToolUse",
		},
		{
			name:    "model declaration uses model id",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT, SourceKey: "codex:model"},
			meta:    map[string]any{"model": "deepseek-flash", "model_provider": "custom"},
			product: "codex",
			want:    "deepseek-flash",
		},
		{
			name:    "model endpoint keeps env var evidence",
			item:    &agentv1.AssetItem{AssetType: agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT, SourceKey: "endpoint:ANTHROPIC_BASE_URL"},
			meta:    map[string]any{"env_var": "ANTHROPIC_BASE_URL", "endpoint": "https://api.deepseek.com/anthropic"},
			product: "claude-code",
			want:    "ANTHROPIC_BASE_URL",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := assetDisplayName(tc.item, tc.meta, tc.product); got != tc.want {
				t.Fatalf("assetDisplayName = %q，期望 %q", got, tc.want)
			}
		})
	}
}

type snapshotScopeStore struct {
	fakeAssetStore
	scopes   []inventory.DiscoveryScope
	complete bool
}

func (f *snapshotScopeStore) ReplaceDiscoveryScopes(_ context.Context, _, _, _ string, scopes []inventory.DiscoveryScope, complete bool) error {
	f.scopes, f.complete = scopes, complete
	return nil
}

func (f *snapshotScopeStore) ListDiscoveryScopes(context.Context, string, string) ([]inventory.DiscoveryScope, error) {
	return f.scopes, nil
}

type snapshotRuntimeStore struct{ recordingRuntimeStore }

func (*snapshotRuntimeStore) PendingActionsForEndpoint(context.Context, string, string) ([]runtime.Action, error) {
	return nil, nil
}

func TestConnectRejectsMalformedSnapshotItemsAndContinues(t *testing.T) {
	good, _ := structpb.NewStruct(map[string]any{"name": "GitHub"})
	bad, _ := structpb.NewStruct(map[string]any{"nested": []any{map[string]any{"bad\x00key": "value"}}})
	snapshot := &agentv1.AssetSnapshot{
		SourceScope: "dsh-mcp", AgentProduct: "deepseek-harness", Complete: true,
		Scopes: []*agentv1.ScanScope{{ScopeKey: "dsh-mcp", Kind: "mcp", Complete: true}},
		Items: []*agentv1.AssetItem{
			{AssetId: "legacy", AssetType: agentv1.AssetType_ASSET_TYPE_MCP_SERVER,
				SourceKey: "deepseek-harness:mcp:cordis.patch.yml:@deepseek-ai/dsh-mcp-client\x00stdio\x00npx\x00"},
			{AssetId: "friendly", AssetType: agentv1.AssetType_ASSET_TYPE_MCP_SERVER, SourceKey: "server\x00key", Metadata: good},
			{AssetId: "metadata", AssetType: agentv1.AssetType_ASSET_TYPE_MCP_SERVER, SourceKey: "metadata", Metadata: bad},
			{AssetId: "valid", AssetType: agentv1.AssetType_ASSET_TYPE_MCP_SERVER, SourceKey: "valid", Metadata: good},
		},
	}
	inst := endpointInst()
	store := &snapshotScopeStore{fakeAssetStore: fakeAssetStore{observedScopes: []string{"dsh-mcp", "old-scope"}}}
	inv := &fakeHeartbeatStore{}
	srv := NewServer(nil, inv, store, nil, &snapshotRuntimeStore{}, nil)
	stream := &fakeStream{ctx: withAuthContext(context.Background(), authContext{Installation: inst}),
		incoming: []*agentv1.AgentMessage{
			{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{InstallationId: inst.InstallationID}}},
			{Body: &agentv1.AgentMessage_AssetSnapshot{AssetSnapshot: snapshot}},
			{Body: &agentv1.AgentMessage_Heartbeat{Heartbeat: &agentv1.AgentHeartbeat{PolicyVersion: "v2"}}},
			{Body: &agentv1.AgentMessage_Events{Events: &agentv1.RuntimeEventBatch{Events: []*agentv1.RuntimeEvent{
				{EventId: "after-snapshot", Sequence: 9},
			}}}},
		},
	}
	if err := srv.Connect(stream); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 1 || store.upserts[0].asset.Name != "GitHub" || len(store.tombstones) != 0 ||
		store.complete || len(store.scopes) != 1 || store.scopes[0].Complete || store.scopes[0].Reason != "invalid_asset_text" {
		t.Fatalf("observations=%+v tombstones=%+v scopes=%+v", store.upserts, store.tombstones, store.scopes)
	}
	sent := stream.sentFrames()
	if !inv.called || inv.got.PolicyVersion != "v2" || sent[len(sent)-1].GetAck().GetAcknowledgedThroughSequence() != 9 {
		t.Fatalf("heartbeat=%+v, frames=%+v", inv.got, sent)
	}
}

type unavailableAssetStore struct {
	fakeAssetStore
	err error
}

func (f *unavailableAssetStore) UpsertAssetObservation(context.Context, string, inventory.Asset, inventory.AssetVersion, inventory.EndpointAssetObservation) error {
	return f.err
}

func TestAssetSnapshotReturnsStorageFailureForReplay(t *testing.T) {
	outage := errors.New("database unavailable")
	store := &unavailableAssetStore{err: outage}
	srv := NewServer(nil, nil, store, nil, nil, nil)
	err := srv.handleAssetSnapshot(context.Background(), endpointInst(), &agentv1.AssetSnapshot{
		Complete: true, Items: []*agentv1.AssetItem{{SourceKey: "valid"}},
	})
	if !errors.Is(err, outage) || len(store.tombstones) != 0 {
		t.Fatalf("err=%v tombstones=%v", err, store.tombstones)
	}
}
