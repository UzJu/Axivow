// Package integration 的跨产品卸载门禁断言。
//
// CLI 卸载需要机器管理员权限和平台下发的授权挑战（uninstall auth gate）。
// L2 黑盒环境不具备这两者，因此未授权 uninstall 必须失败且不改动产品配置；
// 真正的条目清理与恢复语义由各 adapter 包的单测覆盖。

package integration

import (
	"strings"
	"testing"
)

// assertUninstallDenied 断言未授权的 CLI 卸载被安全门禁拒绝。
func assertUninstallDenied(t *testing.T, code int, stderr string) {
	t.Helper()
	if code == 0 {
		t.Fatal("未授权的 uninstall 必须失败")
	}
	if !strings.Contains(stderr, "os_admin_required") && !strings.Contains(stderr, "authorization_unavailable") {
		t.Fatalf("uninstall 未按安全门禁拒绝（期望 os_admin_required/authorization_unavailable）: %s", stderr)
	}
}
