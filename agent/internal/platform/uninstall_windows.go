package platform

import "golang.org/x/sys/windows"

func HasMachineUninstallPrivilege() bool {
	token := windows.GetCurrentProcessToken()
	if !token.IsElevated() {
		return false
	}
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	// CheckTokenMembership requires an impersonation token or the effective token.
	member, err := windows.Token(0).IsMember(admin)
	return err == nil && member
}
