//go:build windows

package egress

// ownerOfFile 在 Windows 不记录 Unix 属主；ACL 由系统继承。
func ownerOfFile(string) (fileOwner, bool) { return fileOwner{}, false }

// chownFile 在 Windows 是 no-op。
func chownFile(string, fileOwner) error { return nil }
