package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestMCPRiskUsesConfigurationAndMatchingToolObservations(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "mcp-risk", "mcp-risk-admin")
	local := newAssetTestEndpoint(t, store, ctx, orgID, "mcp-risk-local")
	remote := newAssetTestEndpoint(t, store, ctx, orgID, "mcp-risk-other")

	const (
		unpinnedID = "00000000-0000-4000-8000-000000000101"
		pinnedID   = "00000000-0000-4000-8000-000000000102"
		unknownID  = "00000000-0000-4000-8000-000000000103"
		remoteID   = "00000000-0000-4000-8000-000000000104"
		emptyID    = "00000000-0000-4000-8000-000000000105"
		toolID     = "00000000-0000-4000-8000-000000000201"
		legacyTool = "00000000-0000-4000-8000-000000000202"
	)
	put := func(id, endpoint, product, name string, kind inventory.AssetType, metadata map[string]any) {
		t.Helper()
		asset := inventory.Asset{ID: id, AssetType: kind, Name: name, AgentProduct: product, Observed: true}
		scope := product
		if metadata["scope"] == "server_listed" {
			scope = "mcp-tool:listed:" + unpinnedID
		}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, inventory.AssetVersion{Version: "v1", ContentHash: "hash-" + id},
			inventory.EndpointAssetObservation{
				EndpointID: endpoint, AgentProduct: product, SourceScope: scope, SourceKey: id,
				PermissionState: "observed", State: "observed", Metadata: metadata,
			}); err != nil {
			t.Fatalf("seeding %s: %v", id, err)
		}
	}
	put(unpinnedID, local, "claude-code", "antd", inventory.AssetTypeMCPServer, map[string]any{
		"transport": "", "command": "npx", "args": []string{"-y", "@example/antd@latest", "--token", "[已脱敏]"}, "mcp_tools_coverage": "listed",
	})
	put(pinnedID, local, "codex", "antd", inventory.AssetTypeMCPServer, map[string]any{
		"transport": "stdio", "command": "npx", "args": []string{"-y", "@example/antd@1.2.3"},
	})
	put(unknownID, remote, "claude-code", "antd", inventory.AssetTypeMCPServer, map[string]any{"command": "npx"})
	put(remoteID, local, "cursor", "remote-antd", inventory.AssetTypeMCPServer, map[string]any{
		"transport": "unknown", "command": "", "endpoint": "https://example.test/mcp",
	})
	put(emptyID, local, "cursor", "empty-service", inventory.AssetTypeMCPServer, map[string]any{
		"transport": "stdio", "command": "server-exe", "mcp_tools_coverage": "listed",
	})
	put(toolID, local, "claude-code", "antd/run_command", inventory.AssetTypeMCPTool, map[string]any{
		"server": "antd", "tool": "run_command", "scope": "server_listed", "server_source_key": unpinnedID, "server_source_scope": "claude-code",
	})
	put(legacyTool, local, "claude-code", "antd/delete_old", inventory.AssetTypeMCPTool, map[string]any{
		"server": "antd", "tool": "delete_old", "scope": "model_visible",
	})

	list, total, err := store.ListMCPServerRisks(ctx, orgID, inventory.MCPServerFilter{}, 50, 0)
	if err != nil || total != 5 || len(list) != 5 {
		t.Fatalf("ListMCPServerRisks: total=%d list=%+v err=%v", total, list, err)
	}
	for _, item := range list {
		detail, err := store.GetMCPServerRisk(ctx, orgID, item.AssetID)
		if err != nil || item.Transport != detail.Transport || item.Target != detail.Target || item.ToolCount != detail.ToolCount || item.FindingCount != detail.FindingCount {
			t.Fatalf("risk list and detail differ: list=%+v detail=%+v err=%v", item, detail, err)
		}
		findings := make(map[string]inventory.MCPFinding, len(detail.Findings))
		for _, finding := range detail.Findings {
			findings[finding.RuleID] = finding
		}
		if item.AssetID == remoteID {
			if detail.Transport != "http" || detail.Target != "https://example.test/mcp" || findings[inventory.RuleMCPServerRemoteTransport].Evidence["endpoint"] != detail.Target {
				t.Fatalf("remote observation: %+v", detail)
			}
			continue
		}
		if item.AssetID == emptyID {
			if detail.ToolInventory != inventory.MCPToolInventoryObserved || detail.ToolCount != 0 {
				t.Fatalf("a successful empty list is observed: %+v", detail)
			}
			continue
		}
		if detail.Transport != "stdio" || detail.Target != "npx" {
			t.Fatalf("stdio observation: %+v", detail)
		}
		if item.AssetID == unpinnedID {
			if detail.ToolCount != 1 || len(detail.Tools) != 1 || detail.Tools[0].Name != "run_command" ||
				findings[inventory.RuleMCPToolRiskyCapability].AssetID != toolID || findings[inventory.RuleMCPServerUnpinnedRunner].Evidence["package_spec"] != "@example/antd@latest" {
				t.Fatalf("expected tool and package evidence: %+v", detail)
			}
		} else if detail.ToolCount != 0 || detail.ToolInventory != inventory.MCPToolInventoryNotObserved || findings[inventory.RuleMCPServerUnpinnedRunner].RuleID != "" {
			t.Fatalf("pinned or unobserved package with no matching tool: %+v", detail)
		}
	}
	if err := store.UpsertAssetObservation(ctx, orgID,
		inventory.Asset{ID: toolID, AssetType: inventory.AssetTypeMCPTool, Name: "antd/run_command", AgentProduct: "claude-code", Observed: true},
		inventory.AssetVersion{Version: "v2", ContentHash: "changed-hash"}, inventory.EndpointAssetObservation{
			EndpointID: local, AgentProduct: "claude-code", SourceScope: "mcp-tool:listed:" + unpinnedID, SourceKey: toolID,
			PermissionState: "observed", Metadata: map[string]any{
				"server": "antd", "tool": "run_command", "scope": "server_listed",
				"server_source_key": unpinnedID, "server_source_scope": "claude-code",
			},
		}); err != nil {
		t.Fatal(err)
	}
	detail, err := store.GetMCPServerRisk(ctx, orgID, unpinnedID)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range detail.Findings {
		if finding.RuleID == inventory.RuleMCPToolDefinitionChanged && finding.Evidence["previous_hash"] == "hash-"+toolID {
			return
		}
	}
	t.Fatalf("missing MCP tool definition change: %+v", detail.Findings)
}
