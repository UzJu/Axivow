//go:build windows

package integration

// ownershipSupported is false on Windows: ACLs are managed by the OS installer
// and os.Chown is a no-op.
func ownershipSupported() bool { return false }

func statPathOwner(string) (managedOwner, bool) { return managedOwner{}, false }

func chownFilePath(string, int, int) error { return nil }
