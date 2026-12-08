//go:build windows

package main

import "golang.org/x/sys/windows"

// allUsersAllowed reports whether this process has an elevated token (LocalSystem
// or an administrator). Registering per-user tasks and writing user profiles
// requires it.
func allUsersAllowed() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
