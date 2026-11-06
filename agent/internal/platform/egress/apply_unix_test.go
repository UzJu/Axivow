//go:build darwin || linux

package egress

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// TestApplyReturnsPermissionErrorWithoutRoot 验证非 root 时在任何系统命令执行前
// 返回明确权限错误，且不会静默声称规则已生效。CI/开发机以 root 运行时跳过，
// 避免测试真的修改本机防火墙。
func TestApplyReturnsPermissionErrorWithoutRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("以 root 运行，跳过非 root 失败路径（不修改本机防火墙）")
	}
	plan, err := Compile(Spec{Enabled: true, DefaultAction: "allow", Rules: []Rule{
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny"},
	}}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	result, err := Apply(context.Background(), plan)
	if err == nil {
		t.Fatalf("非 root 必须返回权限错误，实际成功: %+v", result)
	}
	if !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("错误应匹配 ErrPermissionDenied，实际: %v", err)
	}
	if result.RuleCount != 0 {
		t.Fatalf("失败时不应报告已应用规则: %+v", result)
	}
}

func TestRestoreReturnsPermissionErrorWithoutRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("以 root 运行，跳过非 root 失败路径")
	}
	if err := Restore(context.Background()); !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("非 root Restore 应返回权限错误，实际: %v", err)
	}
}
