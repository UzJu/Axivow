//go:build windows

package integration

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"golang.org/x/sys/windows"
)

// windowsACLOwnerUID is a sentinel uid: Windows ownership is expressed through
// ACLs, so the recorded uid/gid are not real OS identities. InstallOwnership
// only compares them with itself, so a fixed non-zero value keeps capture and
// restore working without exposing SIDs in the managed-owner type.
const windowsACLOwnerUID = 1

// ownershipSupported reports whether this process may grant ACLs to another
// user. Only an elevated machine service (LocalSystem or an administrator) can.
func ownershipSupported() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// statPathOwner reports an existing path as managed with the ACL sentinel.
// Unlike Unix there is no per-file owner to capture; the DACL is repaired from
// the path alone in chownFilePath.
func statPathOwner(path string) (managedOwner, bool) {
	if _, err := os.Lstat(path); err != nil {
		return managedOwner{}, false
	}
	return managedOwner{uid: windowsACLOwnerUID}, true
}

// chownFilePath replaces Unix chown with a Windows grant. uid/gid are ignored:
// the account is derived from the path's profile directory and receives full
// control on the file or directory. Paths outside <drive>\Users are left alone.
func chownFilePath(path string, uid, gid int) error {
	home, ok := windowsHomeForPath(path)
	if !ok {
		return nil
	}
	return platform.SecureUserPath(path, home)
}

// windowsHomeForPath derives <drive>\Users\<name> from a path below a Users
// directory. It is a pure helper so account derivation can be unit tested.
func windowsHomeForPath(path string) (string, bool) {
	clean := filepath.Clean(path)
	volume := filepath.VolumeName(clean)
	if volume == "" {
		return "", false
	}
	rest := strings.TrimPrefix(clean, volume)
	parts := strings.Split(strings.Trim(rest, string(filepath.Separator)), string(filepath.Separator))
	if len(parts) < 2 || !strings.EqualFold(parts[0], "Users") {
		return "", false
	}
	name := strings.TrimSpace(parts[1])
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	return filepath.Join(volume+string(filepath.Separator), "Users", name), true
}
