//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
)

// ErrNotInstalled 表示目标服务/单元不存在；卸载步骤应报告 skipped 而不是 failed。
var ErrNotInstalled = errors.New("Axivow 服务未安装")

// runServiceCommand 可在测试中替换，避免真的调用 systemctl/runuser。
var runServiceCommand = func(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

const (
	systemdUnitPath = "/etc/systemd/system/axivow-agent.service"
	linuxStateDir   = "/var/lib/axivow"
	linuxInstallDir = "/opt/axivow"
	helperUnitName  = "axivow-agent-helper.service"
)

// 全用户修复定时单元路径；抽成变量以便测试注入临时路径。
var (
	userRepairTimerUnit   = "/etc/systemd/system/axivow-agent-users.timer"
	userRepairServiceUnit = "/etc/systemd/system/axivow-agent-users.service"
)

// RemoveHelperTask 是 Windows 计划任务概念，Linux 使用每用户 systemd 单元。
func RemoveHelperTask() error { return ErrNotInstalled }

// RemoveMachineStateDir is a no-op outside Windows.
func RemoveMachineStateDir() error { return nil }

// PurgeInstallDir is a no-op outside Windows.
func PurgeInstallDir() (removed, scheduled []string, failures map[string]error) {
	return nil, nil, nil
}

// UnregisterRunningService removes persistent registration without stopping the
// reporting daemon. Its exit is pending until after its final report.
func UnregisterRunningService() (bool, error) {
	if _, err := os.Lstat(systemdUnitPath); err != nil {
		if os.IsNotExist(err) {
			// systemd can still have the unit loaded even when its file vanished.
			return true, ErrNotInstalled
		}
		return false, err
	}
	if err := runServiceCommand("systemctl", "disable", "axivow-agent.service"); err != nil {
		return false, err
	}
	if err := os.Remove(systemdUnitPath); err != nil {
		return false, err
	}
	if err := runServiceCommand("systemctl", "daemon-reload"); err != nil {
		return false, err
	}
	if _, err := os.Lstat(systemdUnitPath); !os.IsNotExist(err) {
		if err == nil {
			err = fmt.Errorf("服务单元仍存在：%s", systemdUnitPath)
		}
		return false, err
	}
	return true, nil
}

func FinishUnregisterRunningService() error {
	// Waiting for stop from inside the service's own cgroup can deadlock:
	// systemd is waiting for this process. Explicit stop suppresses Restart=always.
	return runServiceCommand("systemctl", "--no-block", "stop", "axivow-agent.service")
}

// RemoveService 停止、禁用并删除 Axivow systemd 单元，返回真实错误。
func RemoveService() error {
	if _, err := os.Stat(systemdUnitPath); err != nil {
		if os.IsNotExist(err) {
			return ErrNotInstalled
		}
		return err
	}
	var errs []error
	if err := runServiceCommand("systemctl", "disable", "--now", "axivow-agent.service"); err != nil {
		errs = append(errs, fmt.Errorf("systemctl disable --now: %w", err))
	}
	if err := os.Remove(systemdUnitPath); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Errorf("删除 %s: %w", systemdUnitPath, err))
	}
	if err := runServiceCommand("systemctl", "daemon-reload"); err != nil {
		errs = append(errs, fmt.Errorf("systemctl daemon-reload: %w", err))
	}
	return errors.Join(errs...)
}

// RemoveHelperTasks 按 home 解析用户，停止并删除每用户 helper systemd 单元。
func RemoveHelperTasks(homes []string) error {
	var errs []error
	found := false
	for _, home := range homes {
		if home == "" {
			continue
		}
		unit := filepath.Join(home, ".config", "systemd", "user", helperUnitName)
		unitExists := false
		if _, err := os.Stat(unit); err == nil {
			unitExists = true
			found = true
		} else if !os.IsNotExist(err) {
			errs = append(errs, err)
			continue
		}
		if unitExists {
			username := filepath.Base(home)
			if account, err := user.Lookup(username); err == nil {
				// 没有活动 user manager（未登录用户没有 /run/user/<uid>）时
				// systemctl --user 必然失败；单元文件仍要删除，但不计为错误。
				if uid, uidErr := strconv.Atoi(account.Uid); uidErr == nil {
					if _, statErr := os.Stat(userRuntimeDirPath(uid)); statErr == nil {
						if err := runServiceCommand("runuser", "-u", username, "--", "env",
							"XDG_RUNTIME_DIR=/run/user/"+account.Uid,
							"systemctl", "--user", "disable", "--now", helperUnitName); err != nil {
							errs = append(errs, fmt.Errorf("停止 %s 的 helper: %w", username, err))
						}
					}
				}
			}
		}
		if err := os.Remove(unit); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("删除 %s: %w", unit, err))
		}
		wantsLink := filepath.Join(filepath.Dir(unit), "default.target.wants", helperUnitName)
		if err := os.Remove(wantsLink); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("删除 %s: %w", wantsLink, err))
		}
		if unitExists {
			// 空的 default.target.wants 也是 Axivow 建出来的目录，一并清理；
			// 用户其他单元仍在使用时 ReadDir 非空，保留。
			wantsDir := filepath.Join(filepath.Dir(unit), "default.target.wants")
			if entries, err := os.ReadDir(wantsDir); err == nil && len(entries) == 0 {
				_ = os.Remove(wantsDir)
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if !found {
		return ErrNotInstalled
	}
	return nil
}

// RemoveUserRepairTimer 删除全用户修复的 systemd timer/unit；未安装时返回 nil。
func RemoveUserRepairTimer() error {
	paths := []string{userRepairTimerUnit, userRepairServiceUnit}
	found := false
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			found = true
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("检查 %s: %w", path, err)
		}
	}
	if !found {
		return nil
	}
	// timer 可能尚未加载；disable 失败不阻止文件清理。
	_ = runServiceCommand("systemctl", "disable", "--now", "axivow-agent-users.timer")
	var errs []error
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("删除 %s: %w", path, err))
		}
	}
	if err := runServiceCommand("systemctl", "daemon-reload"); err != nil {
		errs = append(errs, fmt.Errorf("systemctl daemon-reload: %w", err))
	}
	return errors.Join(errs...)
}

// DefaultStateDir 返回 Linux 机器级状态目录。
func DefaultStateDir() string { return linuxStateDir }

// DefaultInstallDir 返回 Linux 安装目录。
func DefaultInstallDir() string { return linuxInstallDir }

// DefaultHomes 返回 /home/* 下的真实用户目录。
func DefaultHomes() []string {
	return globHomes("/home/*")
}

func globHomes(pattern string) []string {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	sort.Strings(matches)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if info, err := os.Stat(match); err == nil && info.IsDir() {
			out = append(out, match)
		}
	}
	return out
}
