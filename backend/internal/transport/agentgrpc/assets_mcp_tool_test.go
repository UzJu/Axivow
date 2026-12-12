package agentgrpc

import (
	"context"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"google.golang.org/protobuf/types/known/structpb"
)

// A per-tool MCP asset keeps every scrubbed metadata field the Agent sent,
// binds both hashes, and derives a version label when the Agent omits one.
func TestAssetSnapshotMCPToolMapping(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	meta, _ := structpb.NewStruct(map[string]any{
		"server":       "filesystem",
		"tool":         "read_file",
		"scope":        "model_visible",
		"hash_version": "mcp-tool-v1",
		"truncated":    true,
		"is_deferred":  false,
	})
	contentHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	sourceHash := "fedcba9876543210"
	snap := &agentv1.AssetSnapshot{
		AgentProduct:       "claude-code",
		SourceScope:        "mcp:filesystem",
		ObservedAtUnixNano: time.Now().UnixNano(),
		Items: []*agentv1.AssetItem{{
			AssetId:     "a-mcp-tool-1",
			AssetType:   agentv1.AssetType_ASSET_TYPE_MCP_TOOL,
			SourceKey:   "filesystem/read_file",
			ContentHash: contentHash,
			SourceHash:  sourceHash,
			Metadata:    meta,
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 1 {
		t.Fatalf("upserts = %d，期望 1", len(store.upserts))
	}
	got := store.upserts[0]
	if got.asset.AssetType != inventory.AssetTypeMCPTool {
		t.Fatalf("asset_type = %q，期望 %q", got.asset.AssetType, inventory.AssetTypeMCPTool)
	}
	if got.asset.Name != "filesystem/read_file" {
		t.Fatalf("显示名 = %q，期望 filesystem/read_file", got.asset.Name)
	}
	if got.version.ContentHash != contentHash || got.version.SourceHash != sourceHash {
		t.Fatalf("哈希未绑定: %+v", got.version)
	}
	if got.version.Version != contentHash[:12] {
		t.Fatalf("版本 = %q，期望 content_hash 前缀 %q", got.version.Version, contentHash[:12])
	}
	if got.version.ContentState != "not_applicable" {
		t.Fatalf("content_state = %q，期望 not_applicable（工具只采集哈希）", got.version.ContentState)
	}
	for key, want := range map[string]any{
		"server":       "filesystem",
		"tool":         "read_file",
		"scope":        "model_visible",
		"hash_version": "mcp-tool-v1",
		"truncated":    true,
		"is_deferred":  false,
	} {
		if v, ok := got.obs.Metadata[key]; !ok || v != want {
			t.Fatalf("metadata[%q] = %v (存在=%v)，期望 %v", key, v, ok, want)
		}
	}
	if got.obs.Metadata["agent_product"] != "claude-code" {
		t.Fatalf("agent_product metadata = %v", got.obs.Metadata["agent_product"])
	}
}

// A type this build does not know must not be silently relabeled as an agent
// asset; the raw enum value stays as evidence.
func TestAssetSnapshotUnknownAssetTypeIsPreserved(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		Items: []*agentv1.AssetItem{{
			AssetId:   "a-unknown-1",
			AssetType: agentv1.AssetType(99),
			SourceKey: "future:thing",
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 1 {
		t.Fatalf("upserts = %d，期望 1", len(store.upserts))
	}
	got := store.upserts[0]
	if got.asset.AssetType != inventory.AssetTypeUnknown {
		t.Fatalf("asset_type = %q，期望 %q", got.asset.AssetType, inventory.AssetTypeUnknown)
	}
	if got.obs.Metadata["reported_asset_type"] != "99" {
		t.Fatalf("reported_asset_type = %v，期望 \"99\"", got.obs.Metadata["reported_asset_type"])
	}
}

func TestMapAssetTypeUnspecifiedStaysAgent(t *testing.T) {
	if got := mapAssetType(agentv1.AssetType_ASSET_TYPE_UNSPECIFIED); got != inventory.AssetTypeAgent {
		t.Fatalf("UNSPECIFIED = %q，期望 agent（旧 Agent 兼容）", got)
	}
	if got := mapAssetType(agentv1.AssetType_ASSET_TYPE_AGENT); got != inventory.AssetTypeAgent {
		t.Fatalf("AGENT = %q，期望 agent（安装面统计依赖该类型）", got)
	}
	if got := mapAssetType(agentv1.AssetType_ASSET_TYPE_MCP_TOOL); got != inventory.AssetTypeMCPTool {
		t.Fatalf("MCP_TOOL = %q", got)
	}
	if got := mapAssetType(agentv1.AssetType(123)); got != inventory.AssetTypeUnknown {
		t.Fatalf("未知枚举 = %q，期望 unknown", got)
	}
}

func TestTombstoneableScopeExcludesMCPTools(t *testing.T) {
	if tombstoneableScope("mcp-tool:model_visible") {
		t.Fatal("mcp-tool scope 不得被完整快照 tombstone")
	}
	if !tombstoneableScope("user-settings") {
		t.Fatal("普通 scope 应允许 tombstone")
	}
}

func TestMCPToolSnapshotRetiresOnlySuccessfulLists(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	snap := &agentv1.AssetSnapshot{
		AgentProduct: "claude-code",
		Scopes: []*agentv1.ScanScope{
			{ScopeKey: "mcp-tool:listed:server-a", Kind: "mcp_tool", Complete: true, Outcome: agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE},
			{ScopeKey: "mcp-tool:listed:server-b", Kind: "mcp_tool", Outcome: agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL},
			{ScopeKey: "mcp-tool:model_visible", Kind: "mcp_tool", Complete: true, Outcome: agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE},
		},
	}
	if err := srv.handleAssetSnapshot(t.Context(), endpointInst(), snap); err != nil {
		t.Fatal(err)
	}
	if len(store.tombstones) != 1 || store.tombstones[0].product != "claude-code" || store.tombstones[0].scope != "mcp-tool:listed:server-a" ||
		store.tombstones[0].keys == nil || len(store.tombstones[0].keys) != 0 {
		t.Fatalf("unexpected retirement: %+v", store.tombstones)
	}
}
