//go:build linux

package platform

import "os/exec"

// RemoveService stops, disables and deletes the Axivow systemd unit.
func RemoveService() error {
	_ = exec.Command("systemctl", "disable", "--now", "axivow-agent.service").Run()
	_ = exec.Command("rm", "-f", "/etc/systemd/system/axivow-agent.service").Run()
	_ = exec.Command("systemctl", "daemon-reload").Run()
	return nil
}
