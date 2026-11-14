//go:build darwin

package egress

import (
	"os/exec"
	"strconv"
	"strings"
)

// ProcessPath returns the executable path or basename for a peer PID. comm is
// the kernel-reported executable name; it cannot be spoofed by argv.
func ProcessPath(pid int) string {
	if pid <= 0 {
		return ""
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
