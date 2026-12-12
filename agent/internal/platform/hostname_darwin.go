//go:build darwin

package platform

import (
	"os"
	"os/exec"
	"strings"
)

// rawHostname prefers the user-visible Computer Name ("kye的虚拟机") over the BSD
// hostname ("macos-aixvow.shared"), which often differs and is what operators
// expect to see in the console.
func rawHostname() string {
	for _, key := range []string{"ComputerName", "LocalHostName"} {
		out, err := exec.Command("scutil", "--get", key).Output()
		if err == nil {
			if name := strings.TrimSpace(string(out)); name != "" {
				return name
			}
		}
	}
	host, _ := os.Hostname()
	return host
}
