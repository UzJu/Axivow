//go:build windows

package egress

// upstreamDNS returns empty: Windows has no portable resolv.conf equivalent,
// so refreshes use the system resolver and may observe the hosts block.
func upstreamDNS() string { return "" }

// CaptureSystemDNS is not implemented on Windows.
func CaptureSystemDNS() ([]string, error) { return nil, nil }
