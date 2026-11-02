//go:build windows

package runtime

import "os"

// openEventLogForAppend opens the spool file for locked append-only writes.
//
// O_APPEND makes Go request FILE_APPEND_DATA only; LockFileEx then rejects the
// handle with "Access is denied" even though GENERIC_READ is present. Open with
// read/write access instead and seek to the end while holding the file lock.
func openEventLogForAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
}
