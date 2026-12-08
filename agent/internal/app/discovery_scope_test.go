package app

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestBuildScopeResultsCountsHomesAndProjects(t *testing.T) {
	scopes := map[string]*scopeMeta{}
	addScope(scopes, "home:/Users/a", "home", "/Users/a", true)
	addScope(scopes, "project:/Users/a/code/x", "project", "/Users/a/code/x", true)
	addScope(scopes, "project:/Users/a/code/y", "project", "/Users/a/code/y", false)
	assets := []inventory.Asset{
		{SourceScope: "user-settings:/Users/a"},
		{SourceScope: "project-skills:/Users/a/code/x"},
		{SourceScope: "project-mcp:/Users/a/code/x", SourcePath: "/Users/a/code/x/.mcp.json"},
	}
	got := buildScopeResults(scopes, assets)
	byKey := map[string]inventory.ScopeResult{}
	for _, scope := range got {
		byKey[scope.ScopeKey] = scope
	}
	if byKey["home:/Users/a"].AssetCount != 1 {
		t.Fatalf("home asset count = %d", byKey["home:/Users/a"].AssetCount)
	}
	if byKey["project:/Users/a/code/x"].AssetCount != 2 {
		t.Fatalf("project asset count = %d", byKey["project:/Users/a/code/x"].AssetCount)
	}
	if byKey["project:/Users/a/code/y"].Complete {
		t.Fatal("partial scan must mark the scope incomplete")
	}
}

func TestAddScopeAggregatesCompleteness(t *testing.T) {
	scopes := map[string]*scopeMeta{}
	addScope(scopes, "home:/Users/a", "home", "/Users/a", true)
	addScope(scopes, "home:/Users/a", "home", "/Users/a", false)
	if scopes["home:/Users/a"].complete {
		t.Fatal("any failed pass must mark the scope partial")
	}
}

func TestToProtoSnapshotEmptyOutcomeDerivesFromComplete(t *testing.T) {
	// 旧 Agent 未上报 outcome（协议中即 UNSPECIFIED）时，Agent 不得发送
	// UNSPECIFIED，而是按 complete 布尔字段推导；这样往返到 Backend 后仍能
	// 把「未上报」与显式缺口区分开。
	snap := inventory.Snapshot{
		ScanID: "scan-empty",
		Scopes: []inventory.ScopeResult{
			{ScopeKey: "home:/a", Complete: true},
			{ScopeKey: "home:/b", Complete: false},
		},
	}
	out := toProtoSnapshot(snap)
	want := map[string]agentv1.ScanScopeOutcome{
		"home:/a": agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE,
		"home:/b": agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL,
	}
	for _, scope := range out.Scopes {
		got := scope.GetOutcome()
		if got == agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSPECIFIED {
			t.Fatalf("%s 不应把空 outcome 发送为 UNSPECIFIED", scope.GetScopeKey())
		}
		if got != want[scope.GetScopeKey()] {
			t.Fatalf("%s outcome = %v, want %v", scope.GetScopeKey(), got, want[scope.GetScopeKey()])
		}
	}
}

func TestToProtoSnapshotExplicitCompleteIgnoresIncompleteFlag(t *testing.T) {
	// 显式 outcome=complete 时直通 COMPLETE，不被 complete=false 改写。
	snap := inventory.Snapshot{
		Scopes: []inventory.ScopeResult{
			{ScopeKey: "home:/a", Complete: false, Outcome: inventory.ScopeOutcomeComplete},
		},
	}
	out := toProtoSnapshot(snap)
	if got := out.Scopes[0].GetOutcome(); got != agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE {
		t.Fatalf("显式 complete outcome 应直通 COMPLETE，得到 %v", got)
	}
}

func TestToProtoSnapshotScopeOutcome(t *testing.T) {
	snap := inventory.Snapshot{
		ScanID: "scan-1",
		Scopes: []inventory.ScopeResult{
			{ScopeKey: "home:/a", Complete: true},
			{ScopeKey: "home:/b", Complete: false},
			{ScopeKey: "cline-desktop", Complete: false, Outcome: inventory.ScopeOutcomeUnsupported},
			{ScopeKey: "cline-documents", Complete: false, Outcome: inventory.ScopeOutcomeNotApplicable},
			{ScopeKey: "mcp-tool:/x", Complete: false, Outcome: inventory.ScopeOutcomePartial},
		},
	}
	out := toProtoSnapshot(snap)
	want := map[string]agentv1.ScanScopeOutcome{
		"home:/a":         agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE,
		"home:/b":         agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL,
		"cline-desktop":   agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED,
		"cline-documents": agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE,
		"mcp-tool:/x":     agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL,
	}
	for _, scope := range out.Scopes {
		if got := scope.GetOutcome(); got != want[scope.GetScopeKey()] {
			t.Fatalf("%s outcome = %v, want %v", scope.GetScopeKey(), got, want[scope.GetScopeKey()])
		}
	}
}
