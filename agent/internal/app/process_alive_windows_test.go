//go:build windows

package app

import "golang.org/x/sys/windows"

// processAlive reports whether pid still exists. OpenProcess with
// SYNCHRONIZE plus a zero-time wait distinguishes a running process from an
// exited one without terminating it.
func processAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	status, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return false
	}
	return status == uint32(windows.WAIT_TIMEOUT)
}
