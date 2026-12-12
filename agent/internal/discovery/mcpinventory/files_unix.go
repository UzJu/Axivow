//go:build unix

package mcpinventory

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func openOwnedConfig(home, path string) (*os.File, error) {
	homeInfo, err := os.Stat(home)
	if err != nil {
		return nil, err
	}
	owner, ok := homeInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("无法读取 MCP 配置用户身份")
	}
	// A user can change any path component during discovery. Open without
	// blocking on a substituted FIFO and check the actual descriptor's owner.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Uid != owner.Uid || info.Mode&0o022 != 0 || info.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = unix.Close(fd)
		return nil, errors.New("MCP 配置须为该用户拥有且不可被其他用户写入的普通文件")
	}
	return os.NewFile(uintptr(fd), path), nil
}
