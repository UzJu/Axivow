//go:build !darwin && !linux && !windows

package platform

import "os"

// rawHostname returns the OS hostname on platforms without a richer source.
func rawHostname() string {
	host, _ := os.Hostname()
	return host
}
