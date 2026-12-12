//go:build !windows

package runtime

import "os"

func openEventLogForRead(path string) (*os.File, error) {
	return os.Open(path)
}
