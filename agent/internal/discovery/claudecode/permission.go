package claudecode

import (
	"errors"
	"fmt"
	"io/fs"
	"runtime"
)

// readFailureReason keeps the OS error but adds the actionable macOS cause:
// a launchd daemon is subject to TCC, so reading Desktop/Documents/Downloads
// fails with EPERM until the administrator grants Full Disk Access to the
// Agent binary.
func readFailureReason(action string, err error) string {
	if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin" {
		return fmt.Sprintf("%s失败：macOS 拒绝访问，请在“系统设置 → 隐私与安全性 → 完全磁盘访问权限”中为 Axivow Agent 授权：%v", action, err)
	}
	return fmt.Sprintf("%s失败：%v", action, err)
}
