//go:build windows

package platform

import (
	"fmt"
	"os"
)

// ChownToHomeOwner grants the owner of home full control on path while SYSTEM
// and Administrators keep full control. Windows has no cross-user chown:
// ownership stays with the writer (the machine service) and access is granted
// through the DACL instead. Directories get an inheritable (OI)(CI) ACE; files
// get an explicit ACE. Paths outside %SystemDrive%\Users are left untouched.
func ChownToHomeOwner(path, home string) error {
	return secureUserPath(path, home)
}

// SecureUserDir grants the owner of home full control on dir, inherited by new
// children, in addition to SYSTEM and Administrators.
func SecureUserDir(dir, home string) error {
	return secureUserPath(dir, home)
}

// SecureUserPath grants the owner of home full control on an existing file or
// directory. It is used by the integration ownership restore step to repair
// ACLs on files the machine service wrote into a user's home.
func SecureUserPath(path, home string) error {
	return secureUserPath(path, home)
}

func secureUserPath(path, home string) error {
	if !underUsersRoot(home) {
		return nil
	}
	sid, err := helperHomeOwnerSID(home)
	if err != nil {
		return fmt.Errorf("解析 %s 的属主: %w", home, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("检查 %s: %w", path, err)
	}
	// Never follow a planted link: the DACL of the target must not be changed
	// through an attacker-controlled path inside the user's home.
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if err := setDACL(path, secureUserSDDL(sid, info.IsDir())); err != nil {
		return fmt.Errorf("为 %s 授权属主 %s: %w", path, sid, err)
	}
	return nil
}

// secureUserSDDL builds the protected DACL that grants the home owner full
// control alongside SYSTEM and Administrators. Directories inherit the ACE so
// files created later stay accessible to the same user.
func secureUserSDDL(sid string, dir bool) string {
	if dir {
		return fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;%s)", sid)
	}
	return fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)", sid)
}
