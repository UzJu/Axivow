//go:build !darwin

package platform

import "os"

// Hostname returns the OS hostname on Linux and Windows.
func Hostname() string {
	host, _ := os.Hostname()
	return host
}
