//go:build windows

package runtime

import "golang.org/x/sys/windows"

// OSUserID returns the current user's SID string, the stable Windows identity
// (not a display name).
func OSUserID() string {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid == nil {
		return "unknown"
	}
	return user.User.Sid.String()
}
