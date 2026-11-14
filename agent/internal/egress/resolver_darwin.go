//go:build darwin

package egress

import (
	"bufio"
	"os/exec"
	"strings"
)

// systemNameservers returns the configured upstream resolvers from scutil.
// /etc/resolv.conf on macOS points at the local stub, so it must not be used
// as the forwarder target: after this agent rewrites the system resolver it
// would forward to itself.
func systemNameservers() []string {
	out, err := exec.Command("scutil", "--dns").Output()
	if err != nil {
		return nil
	}
	var servers []string
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "nameserver[") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		value := strings.TrimSpace(parts[1])
		if value == "" || seen[value] || isLoopbackAddress(value) || value == "0.0.0.0" {
			continue
		}
		seen[value] = true
		servers = append(servers, value)
	}
	return servers
}

// upstreamDNS returns the first real nameserver for forwarding.
func upstreamDNS() string {
	servers := systemNameservers()
	if len(servers) == 0 {
		return ""
	}
	return servers[0] + ":53"
}

// CaptureSystemDNS returns the current upstream resolvers without changing
// anything. It is used before the system resolver is rewritten.
func CaptureSystemDNS() ([]string, error) { return systemNameservers(), nil }

func isLoopbackAddress(host string) bool {
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}
