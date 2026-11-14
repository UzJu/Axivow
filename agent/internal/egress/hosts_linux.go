//go:build linux

package egress

// HostsPath returns the system hosts file.
func HostsPath() (string, error) { return "/etc/hosts", nil }

func flushCommands() [][]string {
	return [][]string{
		{"resolvectl", "flush-caches"},
		{"systemd-resolve", "--flush-caches"},
	}
}
