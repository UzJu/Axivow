//go:build !windows

package codex

import (
	"os"
	"syscall"
)

// systemFileOwnerIsRoot 报告文件是否属于 uid 0。系统 hooks 只能由 root 管理。
func systemFileOwnerIsRoot(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return false
	}
	return st.Uid == 0
}

// systemChownRoot 把 root 写出的系统文件固定为 root:root。
func systemChownRoot(path string) error {
	return os.Chown(path, 0, 0)
}
