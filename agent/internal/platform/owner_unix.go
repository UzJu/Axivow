//go:build !windows

package platform

import (
	"os"
	"syscall"
)

// ChownToHomeOwner makes path owned by the same user that owns home. Used for
// per-user files written by the root daemon, so the user's Claude Code plugin
// can read its own bridge state without exposing it to every local account.
func ChownToHomeOwner(path, home string) error {
	info, err := os.Stat(home)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(stat.Uid), int(stat.Gid))
}
