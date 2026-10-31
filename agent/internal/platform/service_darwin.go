//go:build darwin

package platform

import "os/exec"

// RemoveService stops and unregisters the Axivow LaunchDaemon. It only touches
// the Axivow-owned label.
func RemoveService() error {
	_ = exec.Command("launchctl", "bootout", "system/com.axivow.agent").Run()
	_ = exec.Command("rm", "-f", "/Library/LaunchDaemons/com.axivow.agent.plist").Run()
	return nil
}
