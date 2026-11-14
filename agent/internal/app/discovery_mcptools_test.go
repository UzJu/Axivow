package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/discovery/mcptools"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const mcpToolBaselineFixture = `{
  "version": "mcp-tool-v1",
  "tools": [
    {
      "server": "github",
      "tool": "search",
      "scope": "model_visible",
      "hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "hash_version": "mcp-tool-v1",
      "description_bytes": 120,
      "truncated": false,
      "first_seen": "2026-11-01T10:00:00Z",
      "last_seen": "2026-11-01T11:00:00Z",
      "observations": 2,
      "changes": 0
    }
  ]
}`

// mcpServerStubAdapter 模拟 Claude Code 发现到一个已配置 MCP server。
type mcpServerStubAdapter struct {
	productStubAdapter
	serverName string
}

func (p mcpServerStubAdapter) Discover(context.Context, string, []string) inventory.Snapshot {
	return inventory.Snapshot{
		Complete: true,
		Assets: []inventory.Asset{{
			AssetID:         "server-" + p.serverName,
			AssetType:       inventory.AssetMCPServer,
			SourceScope:     "user-mcp:/home",
			SourceKey:       "mcp:" + p.serverName,
			PermissionState: inventory.PermissionObserved,
			AgentProduct:    "claude-code",
			Metadata:        map[string]any{"name": p.serverName},
		}},
	}
}

func newMCPToolApp(t *testing.T, baseline string) *App {
	t.Helper()
	dir := t.TempDir()
	registry := integration.NewRegistry()
	if err := registry.Register(mcpServerStubAdapter{
		productStubAdapter: productStubAdapter{id: "claude-code"},
		serverName:         "github",
	}); err != nil {
		t.Fatal(err)
	}
	if baseline != "" {
		if err := os.WriteFile(filepath.Join(dir, mcptools.BaselineFileName), []byte(baseline), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &App{
		logger: slog.Default(),
		config: config.Config{State: config.StateConfig{
			EventSpoolFile: filepath.Join(dir, "events.jsonl"),
		}},
		adapters: registry,
	}
}

func claudeSnapshot(t *testing.T, a *App) inventory.Snapshot {
	t.Helper()
	for _, snap := range a.discoverySnapshots(context.Background(), []string{t.TempDir()}) {
		if snap.AgentProduct == "claude-code" {
			return snap
		}
	}
	t.Fatal("未找到 claude-code 快照")
	return inventory.Snapshot{}
}

func TestDiscoverySnapshotAppendsMCPToolAssets(t *testing.T) {
	snap := claudeSnapshot(t, newMCPToolApp(t, mcpToolBaselineFixture))
	var tool, server *inventory.Asset
	for i := range snap.Assets {
		switch snap.Assets[i].AssetType {
		case inventory.AssetMCPTool:
			tool = &snap.Assets[i]
		case inventory.AssetMCPServer:
			server = &snap.Assets[i]
		}
	}
	if tool == nil {
		t.Fatalf("快照缺少 mcp_tool 资产: %+v", snap.Assets)
	}
	wantKey := "claude-code:mcp-tool:github:search:model_visible"
	if tool.SourceKey != wantKey {
		t.Fatalf("SourceKey = %q，期望 %q", tool.SourceKey, wantKey)
	}
	if tool.AssetID != mcptools.AssetID(wantKey) {
		t.Fatalf("AssetID = %q", tool.AssetID)
	}
	if tool.Metadata["configured"] != true || tool.Metadata["server"] != "github" {
		t.Fatalf("工具未关联到配置 server: %#v", tool.Metadata)
	}
	if len(tool.Relationships) != 1 || tool.Relationships[0].DstAssetID != "server-github" {
		t.Fatalf("关系 = %#v", tool.Relationships)
	}
	if server == nil || server.Metadata["mcp_tools_observed"] != 1 || server.Metadata["mcp_tools_coverage"] != mcptools.CoverageObserved {
		t.Fatalf("server 工具覆盖错误: %#v", server)
	}
	if !snap.Complete {
		t.Fatal("有效基线与完整扫描不应把快照标记为不完整")
	}
	foundScope := false
	for _, scope := range snap.Scopes {
		if scope.Kind == mcptools.ScopeKind {
			foundScope = true
			if scope.Complete {
				t.Fatal("被动工具清单的 scope 不应标记 complete")
			}
			if scope.AssetCount != 1 {
				t.Fatalf("scope AssetCount = %d", scope.AssetCount)
			}
			if !strings.Contains(scope.Reason, "不判定移除") {
				t.Fatalf("scope reason = %q", scope.Reason)
			}
		}
	}
	if !foundScope {
		t.Fatalf("快照缺少 mcp_tool 覆盖条目: %+v", snap.Scopes)
	}
}

func TestDiscoveryMCPToolBaselineMissingMarksCoverage(t *testing.T) {
	snap := claudeSnapshot(t, newMCPToolApp(t, ""))
	var server *inventory.Asset
	for i := range snap.Assets {
		if snap.Assets[i].AssetType == inventory.AssetMCPTool {
			t.Fatalf("无基线时不应伪造 mcp_tool 资产: %+v", snap.Assets[i])
		}
		if snap.Assets[i].AssetType == inventory.AssetMCPServer {
			server = &snap.Assets[i]
		}
	}
	if server == nil {
		t.Fatal("缺少 MCP server 资产")
	}
	if server.Metadata["mcp_tools_coverage"] != mcptools.CoverageNotObserved || server.Metadata["mcp_tools_observed"] != 0 {
		t.Fatalf("server 工具覆盖 = %#v", server.Metadata)
	}
	if !strings.Contains(server.Metadata["mcp_tools_reason"].(string), "不判定工具不存在") {
		t.Fatalf("server 覆盖原因 = %#v", server.Metadata["mcp_tools_reason"])
	}
	if !snap.Complete {
		t.Fatal("缺少基线属于未观测，不应把扫描标记为失败")
	}
}

func TestDiscoveryMCPToolBaselineCorruptMarksSnapshotIncomplete(t *testing.T) {
	snap := claudeSnapshot(t, newMCPToolApp(t, `{"version": "mcp-tool-v1", "tools": [`))
	if snap.Complete {
		t.Fatal("基线损坏时不得把快照标记为完整（会错误推断资产移除）")
	}
	for _, asset := range snap.Assets {
		if asset.AssetType == inventory.AssetMCPTool {
			t.Fatalf("损坏基线不应产生 mcp_tool 资产: %+v", asset)
		}
	}
}

func TestAssetTypeProtoMCPTool(t *testing.T) {
	if got := assetTypeProto(inventory.AssetMCPTool); got != agentv1.AssetType_ASSET_TYPE_MCP_TOOL {
		t.Fatalf("mcp_tool proto 映射 = %v", got)
	}
	snap := inventory.Snapshot{Assets: []inventory.Asset{{
		AssetID:     "tool-1",
		AssetType:   inventory.AssetMCPTool,
		SourceKey:   "claude-code:mcp-tool:github:search:model_visible",
		ContentHash: "hash",
		SourceHash:  "source-hash",
		Metadata:    map[string]any{"server": "github"},
	}}}
	out := toProtoSnapshot(snap)
	if len(out.Items) != 1 {
		t.Fatalf("proto items = %d", len(out.Items))
	}
	item := out.Items[0]
	if item.AssetType != agentv1.AssetType_ASSET_TYPE_MCP_TOOL {
		t.Fatalf("proto AssetType = %v", item.AssetType)
	}
	if item.SourceHash != "source-hash" || item.ContentHash != "hash" {
		t.Fatalf("proto hashes = %q/%q", item.SourceHash, item.ContentHash)
	}
	if meta := item.Metadata.AsMap(); meta["server"] != "github" {
		t.Fatalf("proto metadata = %#v", meta)
	}
}
