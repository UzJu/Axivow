//go:build windows

package app

import "golang.org/x/sys/windows"

// processIsRoot reports whether the process has an elevated token. On Windows
// the machine service runs as LocalSystem (elevated); an elevated administrator
// also has the privileges needed for per-user installs. Codex system hooks
// remain unsupported on Windows and are gated separately.
func processIsRoot() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
