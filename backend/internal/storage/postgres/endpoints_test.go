package postgres

import (
	"reflect"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestMergeCapabilitiesKeepsOtherProducts(t *testing.T) {
	existing := []inventory.Capability{
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PreToolUse", State: "supported"},
		{AgentProduct: "claude-code", Surface: "desktop", Capability: "mods:http.fetch", State: "supported"},
		{AgentProduct: "codex", Surface: "cli", Capability: "hook:PreToolUse", State: "unsupported"},
	}
	incoming := []inventory.Capability{
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PreToolUse", State: "permission_denied"},
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PostToolUse", State: "supported"},
	}
	got := mergeCapabilities(existing, incoming)
	want := []inventory.Capability{
		// The replaced (claude-code, cli) surface is removed from the old
		// entries, while (claude-code, desktop) and (codex, cli) survive.
		{AgentProduct: "claude-code", Surface: "desktop", Capability: "mods:http.fetch", State: "supported"},
		{AgentProduct: "codex", Surface: "cli", Capability: "hook:PreToolUse", State: "unsupported"},
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PreToolUse", State: "permission_denied"},
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PostToolUse", State: "supported"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeCapabilities = %+v，期望 %+v", got, want)
	}
}

func TestMergeCapabilitiesLegacyReportReplacesEverything(t *testing.T) {
	existing := []inventory.Capability{
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PreToolUse", State: "supported"},
	}
	legacy := []inventory.Capability{
		{Surface: "cli", Capability: "hook:PreToolUse", State: "unsupported"},
	}
	if got := mergeCapabilities(existing, legacy); !reflect.DeepEqual(got, legacy) {
		t.Fatalf("旧 Agent 报告应整体替换，得到 %+v", got)
	}
	// An empty legacy report still clears the matrix, matching the old
	// whole-replace behavior.
	if got := mergeCapabilities(existing, nil); len(got) != 0 {
		t.Fatalf("空旧报告应清空能力列表，得到 %+v", got)
	}
}
