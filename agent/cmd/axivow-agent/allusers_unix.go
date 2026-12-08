//go:build !windows

package main

import "os"

// allUsersAllowed reports whether this process may write other users' homes.
func allUsersAllowed() bool { return os.Geteuid() == 0 }
