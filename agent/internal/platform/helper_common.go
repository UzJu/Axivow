package platform

// HelperInstallResult reports what EnsureHelperForUser changed for one user.
// Created is true when the per-user helper registration did not exist before;
// Updated is true when an existing registration was rewritten (binary path,
// config path or unit content). Started reports whether a currently logged-in
// session was asked to start the helper now; a user who is not logged in starts
// it at next login.
type HelperInstallResult struct {
	Installed bool
	Created   bool
	Updated   bool
	Started   bool
}
