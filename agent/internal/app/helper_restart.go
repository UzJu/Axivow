package app

import (
	"context"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"time"
)

// restartUserHelpers starts the per-user helper with the newly replaced binary.
// The helper is a long-running process and keeps the detector code it was
// started with; without this, an upgraded daemon would still answer Hook
// decisions through stale DLP rules.
func (a *App) restartUserHelpers() {
	switch runtime.GOOS {
	case "darwin":
		a.restartDarwinHelpers()
	case "linux":
		a.restartLinuxHelpers()
	case "windows":
		a.restartWindowsHelpers()
	}
}

// restartWindowsHelpers restarts the per-user helper scheduled task so it runs
// the replaced binary. A user who is not logged on has no helper to restart;
// hooks keep working through the local fallback until the next logon.
func (a *App) restartWindowsHelpers() {
	_ = exec.Command("schtasks.exe", "/End", "/TN", "AxivowAgentHelper").Run()
	if err := exec.Command("schtasks.exe", "/Run", "/TN", "AxivowAgentHelper").Run(); err != nil {
		a.logger.Warn("升级后重启 Helper 失败", "task", "AxivowAgentHelper", "error", err)
	}
}

func (a *App) restartDarwinHelpers() {
	plists, _ := filepath.Glob("/Users/*/Library/LaunchAgents/com.axivow.agent.helper.plist")
	for _, plist := range plists {
		username := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(plist))))
		account, err := user.Lookup(username)
		if err != nil {
			a.logger.Warn("升级后无法解析 Helper 用户", "user", username, "error", err)
			continue
		}
		domain := "gui/" + account.Uid
		label := domain + "/com.axivow.agent.helper"
		// Re-bootstrap instead of kickstart: launchd pins the LaunchAgent to the
		// code signature it validated, so a kickstart of a replaced binary is
		// refused (OS_REASON_CODESIGNING) and the helper would stay down.
		_ = exec.Command("launchctl", "asuser", account.Uid, "launchctl", "bootout", label).Run()
		if err := exec.Command("launchctl", "asuser", account.Uid, "launchctl", "bootstrap", domain, plist).Run(); err != nil {
			a.logger.Warn("升级后重启 Helper 失败", "user", username, "error", err)
		}
	}
}

func (a *App) restartLinuxHelpers() {
	units, _ := filepath.Glob("/home/*/.config/systemd/user/axivow-agent-helper.service")
	for _, unit := range units {
		username := filepath.Base(linuxHelperHome(unit))
		account, err := user.Lookup(username)
		if err != nil {
			a.logger.Warn("升级后无法解析 Helper 用户", "user", username, "error", err)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		cmd := exec.CommandContext(ctx, "sudo", "-u", username, "env", "XDG_RUNTIME_DIR=/run/user/"+account.Uid,
			"systemctl", "--user", "restart", "axivow-agent-helper.service")
		if err := cmd.Run(); err != nil {
			a.logger.Warn("升级后重启 Helper 失败", "user", username, "error", err)
		}
		cancel()
	}
}

func linuxHelperHome(unit string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(unit))))
}
