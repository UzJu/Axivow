//go:build darwin

package platform

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func withServiceCommand(t *testing.T, fn func(string, ...string) error) {
	t.Helper()
	previous := runServiceCommand
	previousOutput := runServiceCommandOutput
	runServiceCommand = fn
	// 默认视为作业已加载且在运行；需要断言未运行的分支用 withServiceCommandOutput 覆盖。
	runServiceCommandOutput = func(string, ...string) ([]byte, error) {
		return []byte("state = running\n"), nil
	}
	t.Cleanup(func() {
		runServiceCommand = previous
		runServiceCommandOutput = previousOutput
	})
}

func withServiceCommandOutput(t *testing.T, fn func(string, ...string) ([]byte, error)) {
	t.Helper()
	previous := runServiceCommandOutput
	runServiceCommandOutput = fn
	t.Cleanup(func() { runServiceCommandOutput = previous })
}

func TestDarwinRemoveServiceMissingPlistIsNotInstalled(t *testing.T) {
	if _, err := os.Stat(launchDaemonPlist); err == nil {
		t.Skip("本机已安装 Axivow LaunchDaemon，跳过缺失路径断言")
	}
	// 系统上没有 plist 时必须报告未安装，而不是静默成功。
	withServiceCommand(t, func(string, ...string) error {
		t.Fatal("plist 不存在时不应调用 launchctl")
		return nil
	})
	if err := RemoveService(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("RemoveService = %v，期望 ErrNotInstalled", err)
	}
}

func TestDarwinRemoveHelperTasksBootoutsGuiDomain(t *testing.T) {
	current, err := user.Current()
	if err != nil {
		t.Skipf("无法解析当前用户: %v", err)
	}
	home := filepath.Join(t.TempDir(), current.Username)
	plist := filepath.Join(home, "Library", "LaunchAgents", helperAgentName)
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plist, []byte("plist"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls []string
	withServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})
	if err := RemoveHelperTasks([]string{home}); err != nil {
		t.Fatalf("RemoveHelperTasks: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("应调用一次 launchctl，实际 %v", calls)
	}
	want := "launchctl asuser " + current.Uid + " launchctl bootout gui/" + current.Uid + "/" + helperAgentLabel
	if calls[0] != want {
		t.Fatalf("launchctl 调用 = %q，期望 %q", calls[0], want)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Fatalf("helper plist 未删除: %v", err)
	}
}

func TestDarwinRemoveHelperTasksWithoutUnitsIsNotInstalled(t *testing.T) {
	calls := 0
	withServiceCommand(t, func(string, ...string) error {
		calls++
		return nil
	})
	home := filepath.Join(t.TempDir(), "nosuchuser")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveHelperTasks([]string{home}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("RemoveHelperTasks = %v，期望 ErrNotInstalled", err)
	}
	if calls != 0 {
		t.Fatalf("单元不存在时不得调用 launchctl，实际 %d 次", calls)
	}
}
