//go:build windows

package platform

import "os/exec"

// RemoveService stops and deletes the AxivowAgent Windows service.
func RemoveService() error {
	_ = exec.Command("sc.exe", "stop", "AxivowAgent").Run()
	_ = exec.Command("sc.exe", "delete", "AxivowAgent").Run()
	return nil
}
