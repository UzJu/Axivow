//go:build darwin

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

// RemoveService stops and unregisters the Axivow LaunchDaemon. It only touches
// the Axivow-owned label.
func RemoveService() error {
	_ = exec.Command("launchctl", "bootout", "system/com.axivow.agent").Run()
	_ = exec.Command("rm", "-f", "/Library/LaunchDaemons/com.axivow.agent.plist").Run()
	return nil
}
