//go:build unix

package openclaw

import (
	"fmt"
	"os"
	"syscall"
)

// binaryIdentityPlatformFields adds device and inode numbers so an OpenClaw
// CLI file replaced at the same path with identical size, mtime and mode is
// still detected as a new identity.
func binaryIdentityPlatformFields(info os.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("|%d|%d", uint64(stat.Dev), uint64(stat.Ino))
}
