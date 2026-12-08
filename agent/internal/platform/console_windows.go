//go:build windows

package platform

import (
	"os"

	"golang.org/x/sys/windows"
)

const utf8CodePage = uint32(65001)

// AttachConsoleEncoding 让 CLI 的 UTF-8 输出在 Windows 控制台按 UTF-8 显示。
//
// Go 始终写 UTF-8 字节，而 cmd.exe / Windows PowerShell 的终端按当前代码页
// （中文系统通常是 CP936）解码，直接输出会把中文显示成乱码。检测到标准输出
// 或标准错误确实挂在控制台上时，把该控制台的输出代码页临时切到 UTF-8；返回的
// restore 在命令退出前恢复原代码页，避免影响同一窗口后续的其它程序。
//
// 输出被重定向（管道、日志文件、服务重定向）时不做任何修改，保持 UTF-8，
// 不破坏调用方按 UTF-8 解析的既有行为。
func AttachConsoleEncoding() (restore func()) {
	noop := func() {}
	if !attachedToConsole(os.Stdout) && !attachedToConsole(os.Stderr) {
		return noop
	}
	cp, err := windows.GetConsoleOutputCP()
	if err != nil || cp == 0 || cp == utf8CodePage {
		return noop
	}
	if err := windows.SetConsoleOutputCP(utf8CodePage); err != nil {
		return noop
	}
	return func() { _ = windows.SetConsoleOutputCP(cp) }
}

func attachedToConsole(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
