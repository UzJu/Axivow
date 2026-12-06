//go:build windows

package enrollment

import (
	"testing"

	"golang.org/x/sys/windows"
)

// requireIdentityACLCompatible 在非提升进程下跳过身份写入测试：
// SecurePrivateDir 会把身份目录收紧到 SYSTEM 与 Administrators，普通用户
// 随后无法在该目录创建临时文件。这是机器服务的 ACL 语义，不是写入缺陷。
func requireIdentityACLCompatible(t *testing.T) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("普通 Windows 用户无法写入收紧到 SYSTEM/Administrators 的身份目录")
	}
}
