//go:build windows

package bridgeipc

import (
	"path/filepath"
)

// DefaultRoot 在 Windows 使用机器级 ProgramData 目录；每用户文件仍按 home
// 名区分，helper 以该用户身份写入自己的 home。
func DefaultRoot() string {
	return `C:\ProgramData\Axivow\userstate`
}

// homeKey 在 Windows 尚无可靠的跨账户 SID 解析，使用 home 目录名区分。
// ACL 收紧需在 Windows VM 上验证。
func homeKey(home string) (string, int) {
	base := sanitizeKey(filepath.Base(filepath.Clean(home)))
	if base == "" {
		base = "unknown"
	}
	return base, -1
}

func chownForHome(_, _ string) error { return nil }
