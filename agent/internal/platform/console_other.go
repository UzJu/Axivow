//go:build !windows

package platform

// AttachConsoleEncoding 在 Unix 上是无操作：终端按 UTF-8 解码，Agent 直接写
// UTF-8 即可。
func AttachConsoleEncoding() func() { return func() {} }
