package app

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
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
