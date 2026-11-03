//go:build windows

package osmatrix

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runWindowsServiceTest(t *testing.T) {
	bin := buildAgent(t)
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	dir := filepath.Join(base, fmt.Sprintf("axivow-osmatrix-%d", os.Getpid()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建 ProgramData 测试目录失败: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg := writeConfig(t, dir)
	name := fmt.Sprintf("AxivowOSMatrix%d", os.Getpid())

	sc := func(args ...string) (string, string, error) {
		return runCmd(t, dir, os.Environ(), "", "sc.exe", args...)
	}
	_, _, _ = sc("delete", name)
	t.Cleanup(func() {
		_, _, _ = sc("stop", name)
		_, _, _ = sc("delete", name)
	})

	binPath := fmt.Sprintf(`"%s" run --config "%s"`, bin, cfg)
	if out, errOut, err := sc("create", name, "binPath=", binPath, "start=", "demand"); err != nil {
		t.Fatalf("创建 Windows 服务失败: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	if out, errOut, err := sc("start", name); err != nil {
		t.Fatalf("启动 Windows 服务失败: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	waitFor(t, serviceWaitLimit, "Windows 服务运行", func() (bool, string) {
		out, _, _ := sc("query", name)
		return strings.Contains(out, "RUNNING"), out
	})

	if logData, err := os.ReadFile(filepath.Join(dir, "agent.log")); err == nil {
		t.Logf("Windows 服务日志:\n%s", logData)
	}
	if out, errOut, err := sc("stop", name); err != nil {
		t.Fatalf("停止 Windows 服务失败: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	waitFor(t, serviceWaitLimit, "Windows 服务停止", func() (bool, string) {
		out, _, _ := sc("query", name)
		return strings.Contains(out, "STOPPED"), out
	})
}
