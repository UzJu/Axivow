//go:build linux

package platform

import (
	"os"
	"strings"
)

// rawHostname prefers the systemd friendly name (PRETTY_HOSTNAME) over the
// static hostname, falling back to the kernel hostname.
func rawHostname() string {
	if data, err := os.ReadFile("/etc/machine-info"); err == nil {
		if pretty := prettyHostnameFrom(data); pretty != "" {
			return pretty
		}
	}
	host, _ := os.Hostname()
	return strings.TrimSpace(host)
}
