//go:build linux

package egress

import (
	"os"
	"strconv"
	"strings"
)

// ProcessPath returns the executable path for a peer PID.
func ProcessPath(pid int) string {
	if pid <= 0 {
		return ""
	}
	base := "/proc/" + strconv.Itoa(pid)
	if target, err := os.Readlink(base + "/exe"); err == nil {
		return strings.TrimSuffix(target, " (deleted)")
	}
	if data, err := os.ReadFile(base + "/comm"); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}
