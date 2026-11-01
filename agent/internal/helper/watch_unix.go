//go:build !windows

package helper

import (
	"os"
	"syscall"
)

// restartHelperProcess 用同一进程上的新二进制替换当前 helper 进程。syscall.Exec
// 不依赖 launchd/systemd 是否愿意为已被替换的可执行文件重新签发/校验签名，
// 因此手工替换或包管理器升级后也能立即加载新代码。
func restartHelperProcess(exe string) error {
	return syscall.Exec(exe, os.Args, os.Environ())
}
