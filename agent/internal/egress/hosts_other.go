//go:build !darwin && !linux && !windows

package egress

import "errors"

// HostsPath is unsupported on unhandled platforms.
func HostsPath() (string, error) {
	return "", errors.New("当前平台不支持 hosts 阻断")
}

func flushCommands() [][]string { return nil }
