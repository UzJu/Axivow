//go:build windows

package egress

import (
	"os"
	"path/filepath"
)

// HostsPath returns the Windows hosts file. SystemRoot is a system location,
// not an Axivow configuration source.
func HostsPath() (string, error) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "drivers", "etc", "hosts"), nil
}

func flushCommands() [][]string {
	return [][]string{{"ipconfig", "/flushdns"}}
}
