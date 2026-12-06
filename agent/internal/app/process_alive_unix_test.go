//go:build !windows

package app

import "syscall"

// processAlive reports whether pid still exists. Signal 0 performs the
// existence check without delivering a signal.
func processAlive(pid int) bool {
	return syscall.Kill(pid, syscall.Signal(0)) == nil
}
