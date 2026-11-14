//go:build !windows

package egress

import "os"

// replaceHostsFile uses the atomic temp-file + rename path on Unix.
func replaceHostsFile(path string, data []byte, mode os.FileMode) error {
	return writeFileAtomic(path, data, mode)
}
