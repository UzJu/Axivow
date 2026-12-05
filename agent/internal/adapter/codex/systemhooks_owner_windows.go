//go:build windows

package codex

import "os"

// systemFileOwnerIsRoot 在 Windows 上不适用：SystemHooksSupported 会在任何
// 安装/卸载动作前返回 ErrProductUnsupported。
func systemFileOwnerIsRoot(os.FileInfo) bool { return false }

func systemChownRoot(string) error { return nil }
