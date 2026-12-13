//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const (
	helperLauncherName = "helper-hidden.vbs"
	// helperTaskXMLVersion is bumped whenever the generated task definition
	// changes shape; the recorded XML is compared on every repair run.
	helperTaskXMLVersion = "2"
)

// helperStateDir holds the shared hidden launcher and the per-task XML
// bookkeeping files. It is a variable so tests can redirect it to a temp dir.
// The default is the machine state directory, which also holds the policy cache
// that user Hooks must be able to read; the directory ACL is therefore left as
// inherited by ProgramData and only individual files are tightened.
var helperStateDir = stateDirPath

// helperLauncherScript is the same hidden-window launcher the PowerShell
// installer writes: it starts the per-user helper without a console window.
const helperLauncherScript = `' Axivow per-user helper launcher: start the helper without a console window.
Set sh = CreateObject("WScript.Shell")
If WScript.Arguments.Count < 2 Then WScript.Quit 2
q = Chr(34)
cmd = q & WScript.Arguments(0) & q & " helper --config " & q & WScript.Arguments(1) & q & " --ensure-integration"
sh.Run cmd, 0, False
`

const (
	// helperLauncherSDDL keeps the shared launcher read-only for local users and
	// fully controlled by SYSTEM and Administrators. Local users must be able to
	// read it because the logon task runs wscript.exe in their own session.
	helperLauncherSDDL = "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;BU)"
	// helperTaskStateSDDL protects the recorded task XML; it contains only paths.
	helperTaskStateSDDL = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
)

// RunsAsServiceAccount reports whether the current process runs as a built-in
// service account (SYSTEM, LocalService, NetworkService). Its profile directory
// looks "present" to a machine-wide product install but has no interactive
// session where a per-user helper could run. Profile directories may be owned
// by SYSTEM even for real users, so this checks the process token, not home
// ownership.
func RunsAsServiceAccount() bool {
	token := windows.GetCurrentProcessToken()
	tokenUser, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	sid := tokenUser.User.Sid
	switch sid.String() {
	case "S-1-5-18", "S-1-5-19", "S-1-5-20":
		return true
	}
	return false
}

// EnsureHelperForUser registers a per-user logon task that starts the hidden
// helper for the account owning home. The task runs with the user's
// interactive token at least privilege, so a machine service can provision it
// for any local account even while that user is not logged in.
//
// The task name is derived from the home owner's SID, so it does not depend on
// account names or localization. Re-running with unchanged content keeps the
// existing registration; changed exe/config paths or task XML rebuild it.
func EnsureHelperForUser(home, exePath, userConfig string) (HelperInstallResult, error) {
	var res HelperInstallResult
	home = strings.TrimSpace(home)
	if home == "" {
		return res, fmt.Errorf("注册 helper 失败：home 为空")
	}
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(userConfig) == "" {
		return res, fmt.Errorf("注册 helper 失败（%s）：exePath 或 userConfig 为空", home)
	}

	sid, err := helperHomeOwnerSID(home)
	if err != nil {
		return res, fmt.Errorf("解析 %s 的属主 SID: %w", home, err)
	}
	taskName := helperTaskNameForSID(sid)
	taskXML := helperTaskXML(exePath, userConfig, helperAccountID(sid), taskName)

	if err := os.MkdirAll(helperStateDir, 0o755); err != nil {
		return res, fmt.Errorf("创建 %s: %w", helperStateDir, err)
	}
	launcher := filepath.Join(helperStateDir, helperLauncherName)
	if err := ensureHelperLauncher(launcher); err != nil {
		return res, err
	}

	stateFile := helperTaskStateFile(taskName)
	exists := runServiceCommand("schtasks.exe", "/Query", "/TN", taskName) == nil
	unchanged := false
	if exists {
		if previous, readErr := os.ReadFile(stateFile); readErr == nil && string(previous) == taskXML {
			unchanged = true
		}
	}
	switch {
	case !exists:
		if err := registerHelperTask(taskName, taskXML); err != nil {
			return res, err
		}
		res.Created = true
	case !unchanged:
		if err := registerHelperTask(taskName, taskXML); err != nil {
			return res, err
		}
		res.Updated = true
	}
	if res.Created || res.Updated {
		if err := writeHelperTaskState(stateFile, taskXML); err != nil {
			return res, err
		}
	}
	res.Installed = true

	// Older installers registered one machine-wide task; the per-user task
	// replaces it. Deleting a missing task returns an error, which is fine.
	if !strings.EqualFold(helperTaskName, taskName) {
		_ = runServiceCommand("schtasks.exe", "/Delete", "/TN", helperTaskName, "/F")
	}

	// Start now when the user has a logged-on session. A user who is not
	// signed in starts the helper at next logon; the failure is expected.
	if err := runServiceCommand("schtasks.exe", "/Run", "/TN", taskName); err == nil {
		res.Started = true
	}
	return res, nil
}

// helperHomeOwnerSID resolves the SID of the account that owns home. It reads
// the directory owner first and falls back to resolving the home directory's
// base name, matching the installer's assumption for standard profile folders.
func helperHomeOwnerSID(home string) (string, error) {
	home = longPath(filepath.Clean(home))
	if sd, err := windows.GetNamedSecurityInfo(home, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION); err == nil && sd != nil {
		if owner, _, ownerErr := sd.Owner(); ownerErr == nil && owner != nil {
			// A profile directory owned by the machine (SYSTEM) or the local
			// Administrators group has no interactive logon session; fall back
			// to the account named by the directory instead.
			if sid := owner.String(); sid != "" && sid != "S-1-5-18" && sid != "S-1-5-32-544" {
				return sid, nil
			}
		}
	}
	username := filepath.Base(home)
	if username == "" || username == "." || username == string(filepath.Separator) {
		return "", fmt.Errorf("无法从 %q 解析用户", home)
	}
	sid, err := lookupUserSID(username)
	if err != nil {
		return "", fmt.Errorf("解析用户 %s 的 SID: %w", username, err)
	}
	return sid, nil
}

// longPath 把 8.3 短路径（例如 C:\Users\RUNNER~1）解析为真实名称。账户名
// 查询并不接受所有短形式，而 ACL 修复要从 profile 目录名推导账户。
func longPath(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}

// helperAccountID renders DOMAIN\account for the task principal, falling back
// to the SID when the account cannot be resolved.
func helperAccountID(sidString string) string {
	sid, err := windows.StringToSid(sidString)
	if err != nil {
		return sidString
	}
	account, domain, _, err := sid.LookupAccount("")
	if err != nil || account == "" {
		return sidString
	}
	if domain == "" {
		return account
	}
	return domain + `\` + account
}

// helperTaskNameForSID builds the task name AxivowAgentHelper-<SID>, allowing
// only characters that are safe in a Task Scheduler name and on disk.
func helperTaskNameForSID(sid string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-', r == '_', r == '.':
			return r
		}
		return '-'
	}, strings.TrimSpace(sid))
	if safe == "" {
		safe = "unknown"
	}
	const maxSIDPartLen = 120
	if len(safe) > maxSIDPartLen {
		safe = safe[:maxSIDPartLen]
	}
	return helperTaskName + "-" + safe
}

// helperTaskStateFile is the bookkeeping path for one task's generated XML.
func helperTaskStateFile(taskName string) string {
	return filepath.Join(helperStateDir, taskName+".xml")
}

// helperTaskNamesForHomes returns the per-user task names for homes plus the
// legacy machine-wide names. Homes whose owner cannot be resolved are skipped;
// there is no task that can be derived for them.
func helperTaskNamesForHomes(homes []string) []string {
	return helperTaskNamesForHomesWith(homes, helperHomeOwnerSID)
}

func helperTaskNamesForHomesWith(homes []string, resolve func(string) (string, error)) []string {
	names := make([]string, 0, len(homes)+2)
	seen := make(map[string]bool, len(homes)+2)
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	for _, home := range homes {
		home = strings.TrimSpace(home)
		if home == "" {
			continue
		}
		sid, err := resolve(home)
		if err != nil {
			continue
		}
		add(helperTaskNameForSID(sid))
	}
	add(helperTaskName)
	add(bootTaskName)
	return names
}

// helperTaskXML renders the Task Scheduler definition. All interpolated values
// are XML-escaped; the file must be written as UTF-16 LE with a BOM.
func helperTaskXML(exePath, userConfig, userID, taskName string) string {
	launcher := filepath.Join(helperStateDir, helperLauncherName)
	args := escapeTaskXML(fmt.Sprintf(`//B //Nologo "%s" "%s" "%s"`, launcher, exePath, userConfig))
	return fmt.Sprintf(helperTaskTemplate,
		helperTaskXMLVersion,
		escapeTaskXML(taskName),
		escapeTaskXML(userID),
		escapeTaskXML(userID),
		args,
	)
}

const helperTaskTemplate = `<?xml version="1.0" encoding="UTF-16"?>
<!-- Axivow per-user helper task (xml version %s) -->
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Author>Axivow</Author>
    <Description>Axivow per-user agent helper</Description>
    <URI>\%s</URI>
  </RegistrationInfo>
  <Principals>
    <Principal id="Author">
      <UserId>%s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>%s</UserId>
    </LogonTrigger>
  </Triggers>
  <Actions Context="Author">
    <Exec>
      <Command>%%SystemRoot%%\System32\wscript.exe</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>
`

var taskXMLEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

// escapeTaskXML escapes text for both element content and attribute values.
func escapeTaskXML(s string) string { return taskXMLEscaper.Replace(s) }

// helperTaskXMLBytes encodes the task XML as UTF-16 LE with a BOM, as schtasks
// /XML expects for non-ASCII task definitions.
func helperTaskXMLBytes(content string) []byte {
	units := utf16.Encode([]rune(content))
	out := make([]byte, 2+len(units)*2)
	out[0], out[1] = 0xFF, 0xFE
	for i, unit := range units {
		out[2+i*2] = byte(unit)
		out[3+i*2] = byte(unit >> 8)
	}
	return out
}

// ensureHelperLauncher writes the shared hidden launcher when its content
// changed and always reapplies the restrictive ACL so a tampered DACL is fixed.
func ensureHelperLauncher(path string) error {
	content := strings.ReplaceAll(helperLauncherScript, "\n", "\r\n")
	if existing, err := os.ReadFile(path); err != nil || string(existing) != content {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return fmt.Errorf("写入 helper 启动器 %s: %w", path, err)
		}
	}
	if err := setDACL(path, helperLauncherSDDL); err != nil {
		return fmt.Errorf("收紧 helper 启动器 %s 的 ACL: %w", path, err)
	}
	return nil
}

// registerHelperTask imports one task definition through schtasks /Create /XML.
func registerHelperTask(taskName, taskXML string) error {
	file, err := os.CreateTemp("", "axivow-helper-task-*.xml")
	if err != nil {
		return fmt.Errorf("创建 %s 的临时任务 XML: %w", taskName, err)
	}
	tmpPath := file.Name()
	defer os.Remove(tmpPath)
	if _, err := file.Write(helperTaskXMLBytes(taskXML)); err != nil {
		file.Close()
		return fmt.Errorf("写入临时任务 XML %s: %w", tmpPath, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("关闭临时任务 XML %s: %w", tmpPath, err)
	}
	if err := runServiceCommand("schtasks.exe", "/Create", "/TN", taskName, "/XML", tmpPath, "/F"); err != nil {
		return fmt.Errorf("注册计划任务 %s: %w", taskName, err)
	}
	return nil
}

// writeHelperTaskState records the registered XML so the next repair run can
// tell an unchanged task from a changed exe/config path or XML version.
func writeHelperTaskState(path, taskXML string) error {
	if err := os.WriteFile(path, []byte(taskXML), 0o600); err != nil {
		return fmt.Errorf("写入任务状态 %s: %w", path, err)
	}
	if err := setDACL(path, helperTaskStateSDDL); err != nil {
		return fmt.Errorf("设置任务状态 %s 的 ACL: %w", path, err)
	}
	return nil
}
