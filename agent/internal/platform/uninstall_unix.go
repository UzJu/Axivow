//go:build linux || darwin

package platform

import "os"

func HasMachineUninstallPrivilege() bool { return os.Geteuid() == 0 }
