//go:build windows

package openclaw

import "os"

// binaryIdentityPlatformFields keeps the portable file fields on Windows, where
// os.FileInfo has no stable device/inode pair to add.
func binaryIdentityPlatformFields(os.FileInfo) string {
	return ""
}
