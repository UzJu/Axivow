//go:build !windows

package bridgeipc

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// DefaultRoot 是 daemon 写、helper 读的机器级 handoff 目录。Linux 使用
// systemd RuntimeDirectory=axivow 提供的 /run/axivow；macOS 使用 /var/run。
func DefaultRoot() string {
	if _, err := os.Stat("/run"); err == nil {
		return "/run/axivow"
	}
	return "/var/run/axivow"
}

// homeKey 以 home 所有者的 uid 作为文件名，daemon 与 helper 对同一用户得到
// 相同 key，其他本地用户无法从文件名推断或读取他人 capability。
func homeKey(home string) (string, int) {
	info, err := os.Stat(home)
	if err == nil {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			uid := int(stat.Uid)
			if uid >= 0 {
				return strconv.Itoa(uid), uid
			}
		}
	}
	base := sanitizeKey(filepath.Base(filepath.Clean(home)))
	if base == "" {
		base = "unknown"
	}
	return base, -1
}

// chownForHome 把 handoff 文件交给 home 的所有者，使 helper 可读而其他用户
// 无法读取 0600 文件。
func chownForHome(path, home string) error {
	info, err := os.Stat(home)
	if err != nil {
		return nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(stat.Uid), int(stat.Gid))
}
