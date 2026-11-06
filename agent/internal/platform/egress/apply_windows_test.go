//go:build windows

package egress

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// TestApplyRejectsDefaultDenyOnWindows 验证 default_action=deny 在 netsh 实现上
// 明确返回 unsupported，而不是生成会锁死 Agent 的“拒绝所有 + 放行保护地址”规则。
func TestApplyRejectsDefaultDenyOnWindows(t *testing.T) {
	plan, err := Compile(Spec{Enabled: true, DefaultAction: "deny"}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	result, err := Apply(context.Background(), plan)
	if !errors.Is(err, platform.ErrUnsupported) {
		t.Fatalf("default deny 应返回 ErrUnsupported，实际: %v", err)
	}
	if result.RuleCount != 0 {
		t.Fatalf("失败时不应报告已应用规则: %+v", result)
	}
}
