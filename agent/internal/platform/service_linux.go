//go:build linux

package platform

import "os/exec"

// RemoveHelperTask is a no-op outside Windows.
func RemoveHelperTask() error { return nil }

// RemoveMachineStateDir is a no-op outside Windows.
func RemoveMachineStateDir() error { return nil }

// PurgeInstallDir is a no-op outside Windows.
func PurgeInstallDir() (removed, scheduled []string, failures map[string]error) {
	return nil, nil, nil
}

// RemoveService stops, disables and deletes the Axivow systemd unit.
func RemoveService() error {
	_ = exec.Command("systemctl", "disable", "--now", "axivow-agent.service").Run()
	_ = exec.Command("rm", "-f", "/etc/systemd/system/axivow-agent.service").Run()
	_ = exec.Command("systemctl", "daemon-reload").Run()
	return nil
}
