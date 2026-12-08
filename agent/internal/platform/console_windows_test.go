//go:build windows

package platform

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

var (
	procAllocConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AllocConsole")
	procFreeConsole  = windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole")
)

// TestAttachConsoleEncodingSwitchesConsoleCodePage 在真实 Windows 控制台上验证：
// 挂到控制台时输出代码页被切到 UTF-8，restore 后恢复原值。
func TestAttachConsoleEncodingSwitchesConsoleCodePage(t *testing.T) {
	if r, _, _ := procAllocConsole.Call(); r == 0 {
		t.Skip("无法分配控制台（进程已有控制台或无权限）")
	}
	defer procFreeConsole.Call()

	before, err := windows.GetConsoleOutputCP()
	if err != nil {
		t.Fatalf("GetConsoleOutputCP: %v", err)
	}
	if before == utf8CodePage {
		t.Skip("控制台已是 UTF-8，无法验证切换")
	}
	con, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("打开 CONOUT$: %v", err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = con, con
	t.Cleanup(func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		con.Close()
	})

	restore := AttachConsoleEncoding()
	cp, err := windows.GetConsoleOutputCP()
	if err != nil || cp != utf8CodePage {
		t.Fatalf("控制台输出代码页应切换为 %d，实际 %d (err=%v)", utf8CodePage, cp, err)
	}
	restore()
	cp, err = windows.GetConsoleOutputCP()
	if err != nil || cp != before {
		t.Fatalf("restore 后应恢复 %d，实际 %d (err=%v)", before, cp, err)
	}
}
