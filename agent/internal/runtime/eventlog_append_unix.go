//go:build !windows

package runtime

import "os"

// openEventLogForAppend opens the spool file for append-only writes.
func openEventLogForAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}
