//go:build darwin

package egress

// HostsPath returns the system hosts file.
func HostsPath() (string, error) { return "/etc/hosts", nil }

func flushCommands() [][]string {
	return [][]string{
		{"dscacheutil", "-flushcache"},
		{"killall", "-HUP", "mDNSResponder"},
	}
}
