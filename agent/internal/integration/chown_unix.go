//go:build !windows

package integration

import (
	"os"
	"syscall"
)

// chownToDirOwner restores the owner of a file/dir written by a root machine
// service to the owner of ownerDir (a user home). It is a no-op for non-root
// processes and never fails the install.
func chownToDirOwner(path, ownerDir string) {
	if path == "" || ownerDir == "" || os.Geteuid() != 0 {
		return
	}
	info, err := os.Stat(ownerDir)
	if err != nil {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	_ = os.Chown(path, int(st.Uid), int(st.Gid))
}
