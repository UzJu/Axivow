//go:build !windows

package app

import (
	"os"
	"strconv"
	"syscall"
)

// homeOwnerOSUserID 返回 home 目录属主的 UID。Mods 插件在 Desktop/VS Code
// 等没有 $.process 的表面无法自行取得 uid，但守护进程可以按插件上报的 home
// 属主推导出真实用户身份。Home 不存在或不可读时返回 ok=false，由调用方记录
// 覆盖缺口，不猜测。
func homeOwnerOSUserID(home string) (string, bool) {
	info, err := os.Stat(home)
	if err != nil || !info.IsDir() {
		return "", false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	return strconv.FormatUint(uint64(stat.Uid), 10), true
}
