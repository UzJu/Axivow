//go:build !windows

package execpaths

import "os"

func Privileged() bool                                          { return os.Geteuid() == 0 }
func ServiceAccount() bool                                      { return false }
func RegistryBinDirs(string) []string                           { return nil }
func RegistryDesktop(string, string, string) []DesktopCandidate { return nil }
func PEFileVersion(string) string                               { return "" }
