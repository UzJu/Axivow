//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// userRuntimeDirPath returns the systemd user runtime directory for uid. Tests
// override it to simulate a user with or without an active user manager.
var userRuntimeDirPath = func(uid int) string {
	return filepath.Join("/run/user", strconv.Itoa(uid))
}

// lookupUserById is replaceable in tests; production resolves the account name
// from the uid that owns the home directory.
var lookupUserById = user.LookupId

// systemdQuote quotes an ExecStart argument for systemd's command parser.
func systemdQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// helperServiceUnitContent renders the per-user systemd unit that keeps the
// Axivow helper running inside the user's session.
func helperServiceUnitContent(exePath, userConfig string) string {
	return `[Unit]
Description=Axivow per-user helper

[Service]
Type=simple
ExecStart=` + systemdQuote(exePath) + ` helper --config ` + systemdQuote(userConfig) + ` --ensure-integration
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
`
}

// EnsureHelperForUser writes the per-user systemd unit and starts it through an
// active user manager when one exists. Without an active session it only links
// the unit into default.target.wants so systemd starts it at next login.
func EnsureHelperForUser(home, exePath, userConfig string) (HelperInstallResult, error) {
	var res HelperInstallResult
	if home == "" || exePath == "" || userConfig == "" {
		return res, fmt.Errorf("helper 注册参数不完整: home=%q exe=%q config=%q", home, exePath, userConfig)
	}
	uid, gid, err := homeOwnerUID(home)
	if err != nil {
		return res, fmt.Errorf("解析 %s 属主: %w", home, err)
	}

	unitDir := filepath.Join(home, ".config", "systemd", "user")
	unitPath := filepath.Join(unitDir, helperUnitName)
	wantsDir := filepath.Join(unitDir, "default.target.wants")
	wantsLink := filepath.Join(wantsDir, helperUnitName)
	content := helperServiceUnitContent(exePath, userConfig)

	existed := false
	if _, statErr := os.Stat(unitPath); statErr == nil {
		existed = true
	} else if !os.IsNotExist(statErr) {
		return res, fmt.Errorf("检查 %s: %w", unitPath, statErr)
	}
	changed := false
	if existed {
		current, readErr := os.ReadFile(unitPath)
		if readErr != nil {
			return res, fmt.Errorf("读取 %s: %w", unitPath, readErr)
		}
		changed = string(current) != content
	}
	if !existed || changed {
		if _, err := ensureHelperDir(unitDir, uid, gid); err != nil {
			return res, err
		}
		if err := writeHelperFile(unitPath, []byte(content), uid, gid); err != nil {
			return res, err
		}
		switch {
		case !existed:
			res.Created = true
		case changed:
			res.Updated = true
		}
	}
	res.Installed = true

	runtimeDir := userRuntimeDirPath(uid)
	info, statErr := os.Stat(runtimeDir)
	if statErr != nil || !info.IsDir() {
		// No active user manager: the default.target.wants link makes systemd
		// start the helper at next login.
		if err := ensureHelperWantsLink(wantsDir, wantsLink, unitPath, uid, gid); err != nil {
			return res, err
		}
		return res, nil
	}

	username := ""
	if account, lookupErr := lookupUserById(strconv.Itoa(uid)); lookupErr == nil {
		username = account.Username
	}
	if username == "" {
		// Without a resolvable account name we cannot run the user manager;
		// the wants link still covers the next login.
		if err := ensureHelperWantsLink(wantsDir, wantsLink, unitPath, uid, gid); err != nil {
			return res, err
		}
		return res, nil
	}

	runAsUser := func(args ...string) error {
		full := append([]string{"-u", username, "--", "env", "XDG_RUNTIME_DIR=" + runtimeDir}, args...)
		return runServiceCommand("runuser", full...)
	}
	if err := runAsUser("systemctl", "--user", "daemon-reload"); err != nil {
		linkErr := ensureHelperWantsLink(wantsDir, wantsLink, unitPath, uid, gid)
		return res, errors.Join(fmt.Errorf("以 %s 身份执行 systemctl --user daemon-reload: %w", username, err), linkErr)
	}
	if err := runAsUser("systemctl", "--user", "enable", "--now", helperUnitName); err != nil {
		// Non-systemd or unavailable user manager: keep the link for the next
		// login and report the real cause instead of claiming success.
		linkErr := ensureHelperWantsLink(wantsDir, wantsLink, unitPath, uid, gid)
		return res, errors.Join(fmt.Errorf("以 %s 身份启用 %s: %w", username, helperUnitName, err), linkErr)
	}
	res.Started = true
	return res, nil
}

// ensureHelperWantsLink creates or repairs the default.target.wants symlink to
// the unit and hands it to the home owner.
func ensureHelperWantsLink(wantsDir, linkPath, unitPath string, uid, gid int) error {
	if _, err := ensureHelperDir(wantsDir, uid, gid); err != nil {
		return err
	}
	if info, err := os.Lstat(linkPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if target, readErr := os.Readlink(linkPath); readErr == nil && target == unitPath {
				return nil
			}
		}
		if err := os.Remove(linkPath); err != nil {
			return fmt.Errorf("替换 %s: %w", linkPath, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查 %s: %w", linkPath, err)
	}
	if err := os.Symlink(unitPath, linkPath); err != nil {
		return fmt.Errorf("创建符号链接 %s -> %s: %w", linkPath, unitPath, err)
	}
	if err := os.Lchown(linkPath, uid, gid); err != nil {
		return fmt.Errorf("lchown %s 给 %d:%d: %w", linkPath, uid, gid, err)
	}
	return nil
}
