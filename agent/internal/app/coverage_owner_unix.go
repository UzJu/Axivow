//go:build !windows

package app

import (
	"os"
	"strconv"
	"syscall"
)

// pathOwnerOSUserID 返回 spool 路径（文件或目录）属主的 UID。用于把用户级
// 覆盖缺口归属到真实用户会话；无法读取时返回 ok=false，调用方不得猜测。
func pathOwnerOSUserID(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	return strconv.FormatUint(uint64(stat.Uid), 10), true
}
