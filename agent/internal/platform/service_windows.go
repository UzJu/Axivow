//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	serviceName    = "AxivowAgent"
	helperTaskName = "AxivowAgentHelper"
	installDirPath = `C:\Program Files\Axivow`
	stateDirPath   = `C:\ProgramData\Axivow`
)

// RemoveService stops and deletes the AxivowAgent Windows service.
func RemoveService() error {
	_ = exec.Command("sc.exe", "stop", serviceName).Run()
	_ = exec.Command("sc.exe", "delete", serviceName).Run()
	return nil
}

// RemoveHelperTask deletes the per-user logon helper scheduled task. A missing
// task is not an error.
func RemoveHelperTask() error {
	_ = exec.Command("schtasks.exe", "/Delete", "/TN", helperTaskName, "/F").Run()
	return nil
}

// RemoveMachineStateDir deletes C:\ProgramData\Axivow, but only the fixed
// Axivow-owned location, never an arbitrary configured path.
func RemoveMachineStateDir() error {
	dir := filepath.Clean(stateDirPath)
	if !filepath.IsAbs(dir) || !strings.EqualFold(filepath.Base(dir), "Axivow") {
		return fmt.Errorf("路径不属于 Axivow，拒绝删除：%s", dir)
	}
	return os.RemoveAll(dir)
}

// PurgeInstallDir removes the fixed Axivow install directory. It returns the
// entries removed now, the entries registered for deletion on the next reboot
// (a running executable cannot delete itself), and per-path failures.
func PurgeInstallDir() (removed, scheduled []string, failures map[string]error) {
	dir := filepath.Clean(installDirPath)
	if !filepath.IsAbs(dir) || !strings.EqualFold(filepath.Base(dir), "Axivow") {
		return nil, nil, map[string]error{dir: fmt.Errorf("路径不属于 Axivow，拒绝删除")}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, map[string]error{dir: err}
	}
	failures = map[string]error{}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if removeErr := os.RemoveAll(path); removeErr == nil {
			removed = append(removed, path)
			continue
		} else if scheduleErr := scheduleDeleteOnReboot(path); scheduleErr != nil {
			failures[path] = fmt.Errorf("删除失败：%v；登记重启后删除失败：%v", removeErr, scheduleErr)
			continue
		}
		scheduled = append(scheduled, path)
	}
	if len(scheduled) == 0 {
		if removeErr := os.Remove(dir); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			failures[dir] = removeErr
		}
		return removed, scheduled, failures
	}
	// Schedule the directory after its files so it is emptied before removal
	// at reboot. An empty directory left behind is not a purge failure.
	if scheduleDeleteOnReboot(dir) == nil {
		scheduled = append(scheduled, dir)
	}
	return removed, scheduled, failures
}

// scheduleDeleteOnReboot registers path for deletion when the system reboots.
func scheduleDeleteOnReboot(path string) error {
	name, err := windows.UTF16PtrFromString(filepath.Clean(path))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(name, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
}
