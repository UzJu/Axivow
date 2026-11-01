//go:build windows

package runtime

import "os"

// openEventLogForAppend opens the spool file for append-only writes.
//
// It must request read access as well: LockFileEx requires a handle opened with
// GENERIC_READ or GENERIC_WRITE, and Go drops GENERIC_WRITE for O_WRONLY
// handles opened with O_APPEND. Opening with O_RDWR keeps GENERIC_READ while
// FILE_APPEND_DATA still appends writes at the end of the file.
func openEventLogForAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
}
