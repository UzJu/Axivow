//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
)

// ErrNotInstalled 表示目标 LaunchDaemon/Agent 不存在。
var ErrNotInstalled = errors.New("Axivow 服务未安装")

// runServiceCommand 可在测试中替换，避免真的调用 launchctl。
var runServiceCommand = func(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

// runServiceCommandOutput 采集命令输出（launchctl print 的作业状态），可在测试中替换。
var runServiceCommandOutput = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

const (
	launchDaemonPlist = "/Library/LaunchDaemons/com.axivow.agent.plist"
	darwinStateDir    = "/Library/Application Support/Axivow"
	darwinInstallDir  = "/opt/axivow"
	helperAgentLabel  = "com.axivow.agent.helper"
	helperAgentName   = "com.axivow.agent.helper.plist"
)

// RemoveHelperTask 是 Windows 计划任务概念，macOS 使用每用户 LaunchAgent。
func RemoveHelperTask() error { return ErrNotInstalled }

// RemoveMachineStateDir is a no-op outside Windows.
func RemoveMachineStateDir() error { return nil }

// PurgeInstallDir is a no-op outside Windows.
func PurgeInstallDir() (removed, scheduled []string, failures map[string]error) {
	return nil, nil, nil
}

// The running launchd job can only be booted out after reporting.
func UnregisterRunningService() (bool, error) {
	if err := runServiceCommand("launchctl", "disable", "system/com.axivow.agent"); err != nil {
		return false, err
	}
	if err := os.Remove(launchDaemonPlist); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	return true, nil
}

func FinishUnregisterRunningService() error {
	return runServiceCommand("launchctl", "bootout", "system/com.axivow.agent")
}

// RemoveService 停止并删除 Axivow LaunchDaemon，返回真实错误。
func RemoveService() error {
	if _, err := os.Stat(launchDaemonPlist); err != nil {
		if os.IsNotExist(err) {
			return ErrNotInstalled
		}
		return err
	}
	var errs []error
	if err := runServiceCommand("launchctl", "bootout", "system/com.axivow.agent"); err != nil {
		errs = append(errs, fmt.Errorf("launchctl bootout system/com.axivow.agent: %w", err))
	}
	if err := os.Remove(launchDaemonPlist); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Errorf("删除 %s: %w", launchDaemonPlist, err))
	}
	return errors.Join(errs...)
}

// RemoveHelperTasks 注销每个用户的 LaunchAgent 并删除 plist。
func RemoveHelperTasks(homes []string) error {
	var errs []error
	found := false
	for _, home := range homes {
		if home == "" {
			continue
		}
		plist := filepath.Join(home, "Library", "LaunchAgents", helperAgentName)
		plistExists := false
		if _, err := os.Stat(plist); err == nil {
			plistExists = true
			found = true
		} else if !os.IsNotExist(err) {
			errs = append(errs, err)
			continue
		}
		if plistExists {
			username := filepath.Base(home)
			if account, lookupErr := user.Lookup(username); lookupErr == nil {
				// launchctl 的 gui 域只能通过 asuser 从系统上下文进入。
				if err := runServiceCommand("launchctl", "asuser", account.Uid, "launchctl", "bootout", "gui/"+account.Uid+"/"+helperAgentLabel); err != nil {
					errs = append(errs, fmt.Errorf("注销 %s 的 helper: %w", username, err))
				}
			}
		}
		if err := os.Remove(plist); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("删除 %s: %w", plist, err))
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

// RemoveUserRepairTimer 在 macOS 上没有对应的 timer 单元，机器服务以子进程
// 循环修复，因此是 no-op。
func RemoveUserRepairTimer() error { return nil }

// DefaultStateDir 返回 macOS 机器级状态目录。
func DefaultStateDir() string { return darwinStateDir }

// DefaultInstallDir 返回 macOS 安装目录。
func DefaultInstallDir() string { return darwinInstallDir }

// DefaultHomes 返回 /Users/* 下的真实用户目录。
func DefaultHomes() []string {
	matches, err := filepath.Glob("/Users/*")
	if err != nil {
		return nil
	}
	sort.Strings(matches)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		base := filepath.Base(match)
		if base == "" || base == "Shared" || base == "Guest" || base[0] == '_' {
			continue
		}
		if info, err := os.Stat(match); err == nil && info.IsDir() {
			out = append(out, match)
		}
	}
	return out
}
