//go:build windows

package platform

// ChownToHomeOwner is a no-op on Windows; user ACLs are handled by the
// installer and the daemon runs with the machine account.
func ChownToHomeOwner(path, home string) error {
	return nil
}
