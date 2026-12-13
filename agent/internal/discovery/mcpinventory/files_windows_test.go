package mcpinventory

import (
	"testing"

	"golang.org/x/sys/windows"
)

// useCurrentAccountForTest 让配置所有者校验使用测试进程自身的账户。
// GitHub Windows runner 无法把临时 home 映射到交互式 profile，但文件
// 本身仍由当前用户创建，因此能真实执行 owner SID 比较。
func useCurrentAccountForTest(t *testing.T) {
	t.Helper()
	original := accountForHome
	accountForHome = func(string) (windows.Token, bool, error) {
		return windows.GetCurrentProcessToken(), false, nil
	}
	t.Cleanup(func() { accountForHome = original })
}
