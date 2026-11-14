//go:build !darwin && !linux && !windows

package egress

import "errors"

// SetSystemDNS is only implemented on macOS. Other platforms must point their
// resolver at the loopback server themselves; the manager reports the DNS
// layer as partial rather than pretending the wildcard is enforced.
func SetSystemDNS(_, _ string) error {
	return errors.New("当前平台不支持自动改写系统 DNS")
}

// RestoreSystemDNS is a no-op where SetSystemDNS is unsupported.
func RestoreSystemDNS(_ string) error { return nil }

// systemdnsRestoreAt 在未支持平台没有系统 DNS 状态可恢复。
func systemdnsRestoreAt(_, _ string) error { return nil }
