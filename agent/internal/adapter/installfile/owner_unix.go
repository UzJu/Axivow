//go:build !windows

package installfile

import (
	"os"
	"syscall"
)

// geteuid 与 chownFile 是测试缝。生产路径使用进程 euid 和 os.Chown。
var (
	geteuid   = os.Geteuid
	chownFile = os.Chown
)

// restoreOwner 把 root 机器服务刚写出来的文件交还原属主。非 root 进程无法改属主，直接跳过。
func restoreOwner(path string, info os.FileInfo) {
	if path == "" || info == nil || geteuid() != 0 {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return
	}
	_ = chownFile(path, int(st.Uid), int(st.Gid))
}

// restoreCreated 把 root 新建的用户配置交给所在目录的属主。目录本身属于 root 时保持不动。
func restoreCreated(path string) {
	if path == "" || geteuid() != 0 {
		return
	}
	info, err := os.Stat(filepathDir(path))
	if err != nil {
		return
	}
	restoreOwner(path, info)
}

func filepathDir(path string) string {
	dir := path
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			if i == 0 {
				return "/"
			}
			return path[:i]
		}
	}
	return dir
}
