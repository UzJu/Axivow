//go:build windows

package integration

// chownToDirOwner is a no-op on Windows; ACLs are managed by the OS installer.
func chownToDirOwner(string, string) {}
