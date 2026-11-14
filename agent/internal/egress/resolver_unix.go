//go:build !windows && !darwin

package egress

import (
	"bufio"
	"os"
	"strings"
)

// upstreamDNS reads the first nameserver from /etc/resolv.conf so refreshes
// bypass the hosts file this agent writes.
func upstreamDNS() string {
	file, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			return strings.TrimSpace(fields[1]) + ":53"
		}
	}
	return ""
}

// CaptureSystemDNS returns the resolv.conf nameservers.
func CaptureSystemDNS() ([]string, error) {
	var servers []string
	file, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			servers = append(servers, strings.TrimSpace(fields[1]))
		}
	}
	return servers, nil
}
