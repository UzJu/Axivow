//go:build linux

package platform

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func withLinuxServiceCommand(t *testing.T, fn func(string, ...string) error) {
	t.Helper()
	previous := runServiceCommand
	runServiceCommand = fn
	t.Cleanup(func() { runServiceCommand = previous })
}

func withLinuxUserManager(t *testing.T, runtimeDir string, account *user.User) {
	t.Helper()
	previousRuntime := userRuntimeDirPath
	previousLookup := lookupUserById
	userRuntimeDirPath = func(int) string { return runtimeDir }
	lookupUserById = func(string) (*user.User, error) {
		if account == nil {
			return nil, errors.New("no account")
		}
		return account, nil
	}
	t.Cleanup(func() {
		userRuntimeDirPath = previousRuntime
		lookupUserById = previousLookup
	})
}

func withRepairUnitPaths(t *testing.T) (timerPath, servicePath string) {
	t.Helper()
	dir := t.TempDir()
	previousTimer, previousService := userRepairTimerUnit, userRepairServiceUnit
	userRepairTimerUnit = filepath.Join(dir, "axivow-agent-users.timer")
	userRepairServiceUnit = filepath.Join(dir, "axivow-agent-users.service")
	t.Cleanup(func() {
		userRepairTimerUnit = previousTimer
		userRepairServiceUnit = previousService
	})
	return userRepairTimerUnit, userRepairServiceUnit
}

func TestLinuxHelperServiceUnitContent(t *testing.T) {
	content := helperServiceUnitContent("/opt/axivow/axivow-agent", "/home/alice/.axivow/agent.yaml")
	execStart := `ExecStart="/opt/axivow/axivow-agent" helper --config "/home/alice/.axivow/agent.yaml" --ensure-integration`
	checks := []string{
		execStart,
		"Restart=on-failure",
		"RestartSec=3",
		"WantedBy=default.target",
		"Description=",
	}
	for _, check := range checks {
		if !strings.Contains(content, check) {
			t.Fatalf("unit 缺少 %q:\n%s", check, content)
		}
	}
	if got := systemdQuote(`/a "b" \c`); got != `"/a \"b\" \\c"` {
		t.Fatalf("systemdQuote = %s", got)
	}
}

func TestLinuxEnsureHelperForUserNoSessionCreatesUnitAndWants(t *testing.T) {
	home := t.TempDir()
	runtimeDir := filepath.Join(t.TempDir(), "run-user") // 不存在 = 无活动会话
	withLinuxUserManager(t, runtimeDir, nil)
	withLinuxServiceCommand(t, func(string, ...string) error {
		t.Fatal("无活动 user manager 时不得调用 systemctl")
		return nil
	})
	execPath := "/opt/axivow/axivow-agent"
	userConfig := filepath.Join(home, ".axivow", "agent.yaml")
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	unitPath := filepath.Join(unitDir, helperUnitName)
	wantsLink := filepath.Join(unitDir, "default.target.wants", helperUnitName)
	uid, _, err := homeOwnerUID(home)
	if err != nil {
		t.Fatal(err)
	}

	res, err := EnsureHelperForUser(home, execPath, userConfig)
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if !res.Installed || !res.Created || res.Updated || res.Started {
		t.Fatalf("结果 = %+v，期望 Installed/Created", res)
	}
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != helperServiceUnitContent(execPath, userConfig) {
		t.Fatalf("unit 内容不符：\n%s", raw)
	}
	info, err := os.Stat(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("unit 权限 = %v，期望 0644", info.Mode().Perm())
	}
	target, err := os.Readlink(wantsLink)
	if err != nil {
		t.Fatalf("读取 wants 符号链接: %v", err)
	}
	if target != unitPath {
		t.Fatalf("wants 链接目标 = %q，期望 %q", target, unitPath)
	}
	assertLinuxOwner(t, unitPath, uid)
	assertLinuxOwner(t, wantsLink, uid)
	assertLinuxOwner(t, unitDir, uid)
	assertLinuxOwner(t, filepath.Join(unitDir, "default.target.wants"), uid)

	res, err = EnsureHelperForUser(home, execPath, userConfig)
	if err != nil {
		t.Fatalf("再次 EnsureHelperForUser: %v", err)
	}
	if res.Created || res.Updated || res.Started {
		t.Fatalf("重复调用结果 = %+v，期望幂等", res)
	}
	if target, err := os.Readlink(wantsLink); err != nil || target != unitPath {
		t.Fatalf("重复调用后 wants 链接 = %q, %v", target, err)
	}
}

func TestLinuxEnsureHelperForUserActiveSessionStarts(t *testing.T) {
	home := t.TempDir()
	runtimeDir := filepath.Join(t.TempDir(), "run-user")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	account := &user.User{Username: "alice", Uid: "501"}
	withLinuxUserManager(t, runtimeDir, account)
	var calls []string
	withLinuxServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})

	res, err := EnsureHelperForUser(home, "/opt/axivow/axivow-agent", filepath.Join(home, ".axivow", "agent.yaml"))
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if !res.Installed || !res.Created || !res.Started {
		t.Fatalf("结果 = %+v，期望创建并启动", res)
	}
	prefix := "runuser -u alice -- env XDG_RUNTIME_DIR=" + runtimeDir + " systemctl --user "
	want := []string{
		prefix + "daemon-reload",
		prefix + "enable --now " + helperUnitName,
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("systemctl 调用 = %q，期望 %q", calls, want)
	}
}

func TestLinuxEnsureHelperForUserActiveSessionFailureReportsError(t *testing.T) {
	home := t.TempDir()
	runtimeDir := filepath.Join(t.TempDir(), "run-user")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	withLinuxUserManager(t, runtimeDir, &user.User{Username: "alice"})
	withLinuxServiceCommand(t, func(name string, args ...string) error {
		if len(args) > 0 && args[len(args)-1] == helperUnitName {
			return errors.New("systemd not available")
		}
		return nil
	})

	res, err := EnsureHelperForUser(home, "/opt/axivow/axivow-agent", filepath.Join(home, ".axivow", "agent.yaml"))
	if err == nil || !strings.Contains(err.Error(), "enable") {
		t.Fatalf("期望可诊断的启用错误，实际 %v", err)
	}
	if res.Started {
		t.Fatal("启用失败时不能报告 Started")
	}
	wantsLink := filepath.Join(home, ".config", "systemd", "user", "default.target.wants", helperUnitName)
	if _, err := os.Lstat(wantsLink); err != nil {
		t.Fatalf("启用失败后仍应保留 wants 符号链接: %v", err)
	}
}

func TestLinuxEnsureHelperForUserLookupFailureFallsBackToLink(t *testing.T) {
	home := t.TempDir()
	runtimeDir := filepath.Join(t.TempDir(), "run-user")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	withLinuxUserManager(t, runtimeDir, nil) // 用户名解析失败
	withLinuxServiceCommand(t, func(string, ...string) error {
		t.Fatal("用户名不可解析时不得调用 systemctl")
		return nil
	})

	res, err := EnsureHelperForUser(home, "/opt/axivow/axivow-agent", filepath.Join(home, ".axivow", "agent.yaml"))
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if res.Started {
		t.Fatal("仅建链接时不能报告 Started")
	}
	wantsLink := filepath.Join(home, ".config", "systemd", "user", "default.target.wants", helperUnitName)
	if _, err := os.Lstat(wantsLink); err != nil {
		t.Fatalf("应回退创建 wants 符号链接: %v", err)
	}
}

func TestLinuxRemoveHelperTasksRemovesWantsLink(t *testing.T) {
	home := t.TempDir()
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	wantsDir := filepath.Join(unitDir, "default.target.wants")
	if err := os.MkdirAll(wantsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unitPath := filepath.Join(unitDir, helperUnitName)
	if err := os.WriteFile(unitPath, []byte("unit"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantsLink := filepath.Join(wantsDir, helperUnitName)
	if err := os.Symlink(unitPath, wantsLink); err != nil {
		t.Fatal(err)
	}
	withLinuxServiceCommand(t, func(string, ...string) error { return nil })

	if err := RemoveHelperTasks([]string{home}); err != nil {
		t.Fatalf("RemoveHelperTasks: %v", err)
	}
	if _, err := os.Lstat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("unit 未删除: %v", err)
	}
	if _, err := os.Lstat(wantsLink); !os.IsNotExist(err) {
		t.Fatalf("wants 符号链接未删除: %v", err)
	}
}

func TestLinuxRemoveUserRepairTimer(t *testing.T) {
	timerPath, servicePath := withRepairUnitPaths(t)
	for _, path := range []string{timerPath, servicePath} {
		if err := os.WriteFile(path, []byte("unit"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var calls []string
	withLinuxServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})

	if err := RemoveUserRepairTimer(); err != nil {
		t.Fatalf("RemoveUserRepairTimer: %v", err)
	}
	for _, path := range []string{timerPath, servicePath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s 未删除: %v", path, err)
		}
	}
	want := []string{
		"systemctl disable --now axivow-agent-users.timer",
		"systemctl daemon-reload",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("systemctl 调用 = %q，期望 %q", calls, want)
	}

	calls = nil
	if err := RemoveUserRepairTimer(); err != nil {
		t.Fatalf("未安装时 RemoveUserRepairTimer: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("未安装时不应调用 systemctl，实际 %q", calls)
	}
}

func TestLinuxRemoveUserRepairTimerNotInstalledIsNil(t *testing.T) {
	withRepairUnitPaths(t)
	withLinuxServiceCommand(t, func(string, ...string) error {
		t.Fatal("未安装时不应调用 systemctl")
		return nil
	})
	if err := RemoveUserRepairTimer(); err != nil {
		t.Fatalf("RemoveUserRepairTimer = %v，期望 nil", err)
	}
}

func TestLinuxRemoveUserRepairTimerIgnoresDisableFailure(t *testing.T) {
	timerPath, _ := withRepairUnitPaths(t)
	if err := os.WriteFile(timerPath, []byte("unit"), 0o644); err != nil {
		t.Fatal(err)
	}
	withLinuxServiceCommand(t, func(name string, args ...string) error {
		if len(args) > 0 && args[0] == "disable" {
			return errors.New("unit not loaded")
		}
		return nil
	})
	if err := RemoveUserRepairTimer(); err != nil {
		t.Fatalf("disable 失败应被忽略，实际 %v", err)
	}
	if _, err := os.Stat(timerPath); !os.IsNotExist(err) {
		t.Fatalf("timer 未删除: %v", err)
	}
}

func assertLinuxOwner(t *testing.T, path string, uid int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s Stat_t 断言失败", path)
	}
	if int(stat.Uid) != uid {
		t.Fatalf("%s 属主 uid = %d，期望 %d", path, stat.Uid, uid)
	}
}

func TestLinuxRemoveHelperTasksSkipsStopWithoutUserManager(t *testing.T) {
	current, err := user.Current()
	if err != nil {
		t.Skipf("无法解析当前用户: %v", err)
	}
	home := filepath.Join(t.TempDir(), current.Username)
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unitPath := filepath.Join(unitDir, helperUnitName)
	if err := os.WriteFile(unitPath, []byte("unit"), 0o644); err != nil {
		t.Fatal(err)
	}
	withLinuxUserManager(t, filepath.Join(t.TempDir(), "no-such-runtime"), nil)
	withLinuxServiceCommand(t, func(name string, args ...string) error {
		t.Fatalf("没有活动 user manager 时不应调用 %s %v", name, args)
		return nil
	})
	if err := RemoveHelperTasks([]string{home}); err != nil {
		t.Fatalf("未登录用户不应导致卸载失败: %v", err)
	}
	if _, err := os.Lstat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("unit 未删除: %v", err)
	}
	if _, err := os.Stat(filepath.Join(unitDir, "default.target.wants")); !os.IsNotExist(err) {
		t.Fatalf("空的 wants 目录应删除: %v", err)
	}
}
