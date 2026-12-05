//go:build windows

package app

// processIsRoot 在 Windows 上返回 false；系统托管 Codex hooks 不支持 Windows，
// integration.EnsureCodexSystemHooks 会返回 ErrProductUnsupported。
func processIsRoot() bool { return false }
