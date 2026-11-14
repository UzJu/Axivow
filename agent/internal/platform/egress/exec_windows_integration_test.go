//go:build windows && integration

package egress

import (
	"context"
	"testing"
)

// TestWindowsApplyMissingGroupSucceeds 在真实 Windows VM（管理员）上验证：
// 规则组不存在时 DeleteChain/ApplyChain 都以 0 退出并能真正创建规则。
// 运行：go test -tags integration -run TestWindowsApplyMissingGroupSucceeds ./agent/internal/platform/egress
func TestWindowsApplyMissingGroupSucceeds(t *testing.T) {
	ctx := context.Background()
	exec := newPlatformExecutor()
	table := DefaultTable
	if err := exec.DeleteChain(ctx, table, ChainModel); err != nil {
		t.Fatalf("删除不存在的规则组必须成功: %v", err)
	}
	chain := Chain{Name: ChainModel, Rules: []CompiledRule{{
		Network: mustNetworkForTest(t), Port: 443, Protocol: ProtocolTCP, Action: ActionDeny,
	}}}
	result, err := exec.ApplyChain(ctx, table, chain)
	if err != nil {
		t.Fatalf("ApplyChain: %v", err)
	}
	if result.RuleCount != 1 {
		t.Fatalf("RuleCount = %d", result.RuleCount)
	}
	list, err := exec.List(ctx, table)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list == "" {
		t.Fatal("规则组创建后 List 不应为空")
	}
	if err := exec.Delete(ctx, table); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}
