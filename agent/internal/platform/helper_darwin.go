//go:build darwin

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// helperPlistContent renders the per-user LaunchAgent used to keep an Axivow
// helper running in the user's GUI session.
func helperPlistContent(exePath, userConfig, home string) string {
	logPath := filepath.Join(home, ".axivow", "helper.log")
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + xmlEscape(helperAgentLabel) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exePath) + `</string>
		<string>helper</string>
		<string>--config</string>
		<string>` + xmlEscape(userConfig) + `</string>
		<string>--ensure-integration</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>` + xmlEscape(logPath) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`
}

// EnsureHelperForUser writes the per-user LaunchAgent and starts it in the
// user's GUI session when one exists. A user who is not logged in gets the
// plist loaded at next login; that is not an error.
func EnsureHelperForUser(home, exePath, userConfig string) (HelperInstallResult, error) {
	var res HelperInstallResult
	if home == "" || exePath == "" || userConfig == "" {
		return res, fmt.Errorf("helper 注册参数不完整: home=%q exe=%q config=%q", home, exePath, userConfig)
	}
	uid, gid, err := homeOwnerUID(home)
	if err != nil {
		return res, fmt.Errorf("解析 %s 属主: %w", home, err)
	}

	agentsDir := filepath.Join(home, "Library", "LaunchAgents")
	plistPath := filepath.Join(agentsDir, helperAgentName)
	content := helperPlistContent(exePath, userConfig, home)

	existed := false
	if _, statErr := os.Stat(plistPath); statErr == nil {
		existed = true
	} else if !os.IsNotExist(statErr) {
		return res, fmt.Errorf("检查 %s: %w", plistPath, statErr)
	}
	changed := false
	if existed {
		current, readErr := os.ReadFile(plistPath)
		if readErr != nil {
			return res, fmt.Errorf("读取 %s: %w", plistPath, readErr)
		}
		changed = string(current) != content
	}
	wrote := !existed || changed
	if wrote {
		if _, err := ensureHelperDir(agentsDir, uid, gid); err != nil {
			return res, err
		}
		if err := writeHelperFile(plistPath, []byte(content), uid, gid); err != nil {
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

	uidText := strconv.Itoa(uid)
	domain := "gui/" + uidText + "/" + helperAgentLabel
	bootstrap := func() {
		if err := runServiceCommand("launchctl", "asuser", uidText, "launchctl", "bootstrap", "gui/"+uidText, plistPath); err == nil {
			res.Started = true
		}
		// launchd can load the job without starting it (observed on macOS 27 at
		// install time). Kickstart makes the repair pass converge immediately;
		// a failure here is retried on the next pass.
		if err := runServiceCommand("launchctl", "asuser", uidText, "launchctl", "kickstart", "-k", domain); err == nil {
			res.Started = true
		}
	}
	switch {
	case wrote:
		// bootout fails when the agent was never loaded; that is expected.
		_ = runServiceCommand("launchctl", "asuser", uidText, "launchctl", "bootout", domain)
		bootstrap()
	default:
		// Unchanged registration: do not restart a running helper, but load it
		// when missing and kickstart a loaded job that is not running (for
		// example after the process exited before launchd could keep it alive).
		out, printErr := runServiceCommandOutput("launchctl", "asuser", uidText, "launchctl", "print", domain)
		switch {
		case printErr != nil:
			bootstrap()
		case !strings.Contains(string(out), "state = running"):
			if err := runServiceCommand("launchctl", "asuser", uidText, "launchctl", "kickstart", "-k", domain); err == nil {
				res.Started = true
			}
		}
	}
	return res, nil
}
