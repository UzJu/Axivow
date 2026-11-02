//go:build !windows

package osmatrix

import "testing"

// runWindowsServiceTest 只在 Windows 上实现；其他平台不会走到这里。
func runWindowsServiceTest(t *testing.T) {
	t.Skip("仅在 Windows 上运行")
}
