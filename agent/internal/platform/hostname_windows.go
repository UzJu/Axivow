//go:build windows

package platform

import (
	"os"

	"golang.org/x/sys/windows"
)

// rawHostname uses GetComputerNameEx instead of os.Hostname: Go's Windows
// Hostname calls GetComputerName, which returns the NetBIOS name truncated to
// 15 characters.
func rawHostname() string {
	buf := make([]uint16, 256)
	for {
		n := uint32(len(buf))
		err := windows.GetComputerNameEx(windows.ComputerNameDnsHostname, &buf[0], &n)
		if err == nil {
			return windows.UTF16ToString(buf[:n])
		}
		if err == windows.ERROR_MORE_DATA && int(n) > len(buf) {
			buf = make([]uint16, n)
			continue
		}
		host, _ := os.Hostname()
		return host
	}
}
