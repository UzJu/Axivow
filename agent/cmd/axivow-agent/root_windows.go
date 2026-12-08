//go:build windows

package main

// processIsRoot 在 Windows 上无意义：system-install/system-uninstall 会先由
// codex.SystemHooksSupported 返回 ErrProductUnsupported。
func processIsRoot() bool { return false }
