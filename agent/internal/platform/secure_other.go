//go:build !windows

package platform

import "os"

// SecurePrivateDir 在 Unix 上是无操作：0700/0600 已经限制了访问。
func SecurePrivateDir(string) error { return nil }

// SecureCurrentUserFile enforces the per-user file mode on Unix.
func SecureCurrentUserFile(path string) error { return os.Chmod(path, 0600) }

// SecureUserFile 在 Unix 上同样由文件属主与 0600 权限保证，无需额外处理。
func SecureUserFile(string, string) error { return nil }
