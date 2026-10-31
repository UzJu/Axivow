package app

import (
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestRememberSnapshotKeepsNewestPerProduct(t *testing.T) {
	a := &App{}
	first := &agentv1.AssetSnapshot{ScanId: "claude-1", AgentProduct: "claude-code"}
	second := &agentv1.AssetSnapshot{ScanId: "codex-1", AgentProduct: "codex"}
	newer := &agentv1.AssetSnapshot{ScanId: "claude-2", AgentProduct: "claude-code"}

	a.rememberSnapshot(first)
	a.rememberSnapshot(second)
	a.rememberSnapshot(newer)
	a.rememberSnapshot(nil)

	if len(a.lastSnapshots) != 2 {
		t.Fatalf("缓存快照数 = %d，期望每产品一条共 2 条", len(a.lastSnapshots))
	}
	for _, snap := range a.lastSnapshots {
		if snap.GetAgentProduct() == "claude-code" && snap.GetScanId() != "claude-2" {
			t.Fatalf("同产品应保留最新快照，实际 %q", snap.GetScanId())
		}
	}
}
