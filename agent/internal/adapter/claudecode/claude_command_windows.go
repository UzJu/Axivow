//go:build windows

package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
)

// platformClaudeCandidates returns Windows install locations, appended after
// the shared user-local candidates. %APPDATA% and %LOCALAPPDATA% are derived
// from home so the machine service can resolve a user's npm/native install;
// the process environment would point at the service account instead.
// %ProgramFiles% is read only to locate third-party Claude Code installations.
// They are not Axivow configuration and never override Axivow settings, which
// remain YAML-only.
func platformClaudeCandidates(home string) []string {
	appData, _ := os.UserConfigDir()
	localAppData := os.Getenv("LOCALAPPDATA")
	if home != "" {
		appData = filepath.Join(home, "AppData", "Roaming")
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	programFiles := os.Getenv("ProgramFiles")
	candidates := windowsClaudeCandidates(home, appData, localAppData, programFiles)
	for _, dir := range execpaths.RegistryBinDirs(home) {
		candidates = append(candidates, execpaths.Candidates(dir, "claude", "windows")...)
	}
	return candidates
}

// windowsClaudeCandidates is the testable part of platformClaudeCandidates.
func windowsClaudeCandidates(home, appData, localAppData, programFiles string) []string {
	candidates := make([]string, 0, 5)
	if appData != "" {
		candidates = append(candidates,
			filepath.Join(appData, "npm", "claude.cmd"),
			filepath.Join(appData, "npm", "claude.exe"),
		)
	}
	if localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "Programs", "claude", "claude.exe"))
	}
	if home != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "claude.exe"))
	}
	if programFiles != "" {
		candidates = append(candidates, filepath.Join(programFiles, "Claude", "claude.exe"))
	}
	return candidates
}

// claudeCommandContext builds the command for a resolved Claude Code binary.
// CreateProcess cannot start a batch file, so .cmd/.bat launchers (the npm
// shim is usually %APPDATA%\npm\claude.cmd) must run through cmd.exe. Go's
// exec.Command does not add that wrapper: its documentation states that
// cmd.exe and batch files use a different unquoting algorithm than
// CommandLineToArgvW and that the caller must supply SysProcAttr.CmdLine.
// Context cancellation kills cmd.exe; a child it already started may outlive
// the deadline.
func claudeCommandContext(ctx context.Context, path string, args ...string) *exec.Cmd {
	if !isBatchLauncher(path) {
		return exec.CommandContext(ctx, path, args...)
	}
	cmdLine := batchCmdLine(path, args)
	cmd := exec.CommandContext(ctx, "cmd.exe")
	cmd.Args = []string{"cmd.exe", "/d", "/s", "/c", cmdLine}
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdLine}
	return cmd
}

// isBatchLauncher reports whether path is a cmd.exe batch script.
func isBatchLauncher(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		return true
	default:
		return false
	}
}

// batchCmdLine renders a cmd.exe command line. /d disables AutoRun scripts and
// /s makes cmd strip exactly the outer quote pair added here. Every token is
// quoted because cmd.exe, unlike CommandLineToArgvW consumers, does not treat
// backslash as an escape character; embedded quotes are doubled defensively
// (a Windows path cannot contain a quote).
func batchCmdLine(path string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	for _, value := range append([]string{path}, args...) {
		parts = append(parts, quoteCmdToken(value))
	}
	return `/d /s /c "` + strings.Join(parts, " ") + `"`
}

func quoteCmdToken(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}
