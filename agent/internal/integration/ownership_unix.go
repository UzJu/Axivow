//go:build !windows

package integration

import (
	"os"
	"syscall"
)

// ownershipSupported reports whether this process may chown files to another
// user. A root machine service can; a per-user helper cannot.
func ownershipSupported() bool { return os.Geteuid() == 0 }

// statPathOwner returns the uid/gid that own path without following a final
// symlink. Capture must record the link itself, never its target.
func statPathOwner(path string) (managedOwner, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return managedOwner{}, false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return managedOwner{}, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return managedOwner{}, false
	}
	return managedOwner{uid: int(st.Uid), gid: int(st.Gid)}, true
}

func chownFilePath(path string, uid, gid int) error { return os.Chown(path, uid, gid) }
