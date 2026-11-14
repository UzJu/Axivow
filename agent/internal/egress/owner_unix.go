//go:build !windows

package egress

import (
	"os"
	"syscall"
)

// ownerOfFile 记录文件当前属主；文件不存在或无法取 stat 时返回 false。
func ownerOfFile(path string) (fileOwner, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return fileOwner{}, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileOwner{}, false
	}
	return fileOwner{UID: int(stat.Uid), GID: int(stat.Gid)}, true
}

// chownFile 把文件交还给记录的属主；文件不存在时视为成功。
func chownFile(path string, owner fileOwner) error {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.Chown(path, owner.UID, owner.GID)
}
