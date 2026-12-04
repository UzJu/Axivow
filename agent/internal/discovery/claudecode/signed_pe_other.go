//go:build !windows

package claudecode

import "context"

func signedClaudePE(context.Context, string) string { return "" }
