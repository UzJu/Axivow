//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	serviceName     = "AxivowAgent"
	helperTaskName  = "AxivowAgentHelper"
	bootTaskName    = "AxivowAgentBoot"
	installDirPath  = `C:\Program Files\Axivow`
	stateDirPath    = `C:\ProgramData\Axivow`
	windowsHomeGlob = `C:\Users\*`
)

// ErrNotInstalled 表示目标服务/任务不存在。
var ErrNotInstalled = errors.New("Axivow 服务未安装")

// runServiceCommand 可在测试中替换。
var runServiceCommand = func(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

// The SCM completes deletion after the service has stopped.
func UnregisterRunningService() (bool, error) {
	if out, err := exec.Command("sc.exe", "query", serviceName).CombinedOutput(); err != nil {
		if strings.Contains(string(out), "1060") {
			return false, ErrNotInstalled
		}
		return false, fmt.Errorf("查询服务 %s: %w: %s", serviceName, err, strings.TrimSpace(string(out)))
	}
	if err := runServiceCommand("sc.exe", "config", serviceName, "start=", "disabled"); err != nil {
		return false, err
	}
	if err := runServiceCommand("sc.exe", "delete", serviceName); err != nil {
		return false, err
	}
	return true, nil
}

func FinishUnregisterRunningService() error { return nil }

// RemoveService 停止并删除 AxivowAgent Windows 服务；不存在时返回 ErrNotInstalled。
func RemoveService() error {
	out, err := exec.Command("sc.exe", "query", serviceName).CombinedOutput()
	if err != nil {
		message := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(message, "1060") || strings.Contains(message, "does not exist") || strings.Contains(message, "不存在") {
			return ErrNotInstalled
		}
		return fmt.Errorf("查询服务 %s 失败: %v: %s", serviceName, err, message)
	}
	var errs []error
	if out, err := exec.Command("sc.exe", "stop", serviceName).CombinedOutput(); err != nil {
		// 1062 表示服务未在运行；停止阶段可忽略。
		message := strings.ToLower(string(out))
		if !strings.Contains(message, "1062") && !strings.Contains(message, "not started") {
			errs = append(errs, fmt.Errorf("停止服务 %s: %v: %s", serviceName, err, strings.TrimSpace(message)))
		}
	}
	if out, err := exec.Command("sc.exe", "delete", serviceName).CombinedOutput(); err != nil {
		errs = append(errs, fmt.Errorf("删除服务 %s: %v: %s", serviceName, err, strings.TrimSpace(string(out))))
	}
	return errors.Join(errs...)
}

// RemoveHelperTask 删除每用户登录 helper 与启动兜底计划任务；不存在时返回
// ErrNotInstalled。兼容旧调用点。
func RemoveHelperTask() error {
	return RemoveHelperTasks(nil)
}

// RemoveHelperTasks 删除 Axivow 自有的计划任务。任务名是固定的 Axivow 名称，
// 不按 home 变化；homes 参数保留以匹配跨平台接口。
func RemoveHelperTasks(homes []string) error {
	var errs []error
	removed := false
	for _, name := range []string{helperTaskName, bootTaskName} {
		if err := runServiceCommand("schtasks.exe", "/Query", "/TN", name); err != nil {
			continue
		}
		removed = true
		if err := runServiceCommand("schtasks.exe", "/Delete", "/TN", name, "/F"); err != nil {
			errs = append(errs, fmt.Errorf("删除计划任务 %s: %w", name, err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if !removed {
		return ErrNotInstalled
	}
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

// DefaultStateDir 返回 Windows 机器级状态目录。
func DefaultStateDir() string { return stateDirPath }

// DefaultInstallDir 返回 Windows 安装目录。
func DefaultInstallDir() string { return installDirPath }

// DefaultHomes 返回 C:\Users\* 下的真实用户目录。
func DefaultHomes() []string {
	matches, err := filepath.Glob(windowsHomeGlob)
	if err != nil {
		return nil
	}
	sort.Strings(matches)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		base := filepath.Base(match)
		if strings.EqualFold(base, "Public") || strings.EqualFold(base, "Default") ||
			strings.EqualFold(base, "All Users") || strings.EqualFold(base, "Default User") {
			continue
		}
		if info, err := os.Stat(match); err == nil && info.IsDir() {
			out = append(out, match)
		}
	}
	return out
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
