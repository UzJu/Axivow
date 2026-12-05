//go:build !windows

package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallSystemHooksRejectsNonRootOwnership 校验生产模式下的 owner 检查：
// 预先存在、属主不是 root 的目录必须被拒绝。root 环境无法构造该条件，跳过。
func TestInstallSystemHooksRejectsNonRootOwnership(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 环境下临时目录天然属于 root，无法覆盖非 root 属主拒绝")
	}
	opts := systemTestOptions(t)
	dir := filepath.Dir(opts.HooksPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	opts.EnforceOwnership = true
	if _, err := InstallSystemHooks(opts); err == nil {
		t.Fatal("非 root 所有的系统配置目录必须被拒绝")
	} else if !strings.Contains(err.Error(), "root 所有") {
		t.Fatalf("错误应说明属主问题: %v", err)
	}
}
