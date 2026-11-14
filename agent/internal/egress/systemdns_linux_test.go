//go:build linux

package egress

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestSystemDNSBackupRestore(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "resolv.conf")
	original := "nameserver 9.9.9.9\nnameserver 1.1.1.1\n"
	if err := os.WriteFile(conf, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := resolvConfPath
	resolvConfPath = conf
	previousResolved := resolvedStateFn
	resolvedStateFn = func() bool { return false }
	defer func() {
		resolvConfPath = previous
		resolvedStateFn = previousResolved
	}()

	state := filepath.Join(dir, "dns-state")
	if err := SetSystemDNS("127.0.0.1:53", state); err != nil {
		t.Fatalf("SetSystemDNS: %v", err)
	}
	data, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "127.0.0.1") {
		t.Fatalf("resolv.conf not rewritten: %s", data)
	}
	if err := RestoreSystemDNS(state); err != nil {
		t.Fatalf("RestoreSystemDNS: %v", err)
	}
	data, _ = os.ReadFile(conf)
	if string(data) != original {
		t.Fatalf("resolv.conf not restored: %s", data)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("state file not removed")
	}
}

func TestUnknownDNSStateModeIsRefused(t *testing.T) {
	dir := t.TempDir()
	resolv := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(resolv, []byte("nameserver 9.9.9.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "dns-state.json")
	if err := os.WriteFile(state, []byte(`{"mode":"weird-mode"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := systemdnsRestoreAt(state, resolv); err == nil {
		t.Fatal("未知 mode 必须返回错误")
	}
	data, err := os.ReadFile(resolv)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "nameserver 9.9.9.9\n" {
		t.Fatalf("未知 mode 不应改写 resolv.conf: %s", data)
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("失败时不应删除状态文件: %v", err)
	}
}

func TestSystemDNSRejectsNonLoopback(t *testing.T) {
	if err := SetSystemDNS("10.0.0.1:53", "state"); err == nil {
		t.Fatal("non-loopback listen must be rejected")
	}
}

func TestResolvedDropinAppliedAndRestored(t *testing.T) {
	dir := t.TempDir()
	dropinDir := filepath.Join(dir, "resolved.conf.d")
	previousDir, previousState, previousSystemctl, previousResolvectl := resolvedDropinDir, resolvedStateFn, systemctlFn, resolvectlFn
	resolvedDropinDir = dropinDir
	resolvedStateFn = func() bool { return true }
	var calls []string
	systemctlFn = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	resolvectlFn = func() (string, error) {
		return "Global: 127.0.0.1\nLink 2 (eth0): 10.0.0.1\n", nil
	}
	defer func() {
		resolvedDropinDir, resolvedStateFn, systemctlFn, resolvectlFn = previousDir, previousState, previousSystemctl, previousResolvectl
	}()

	state := filepath.Join(dir, "dns-state.json")
	if err := SetSystemDNS("127.0.0.1:53", state); err != nil {
		t.Fatalf("SetSystemDNS: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dropinDir, resolvedDropinName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "DNS=127.0.0.1") {
		t.Fatalf("drop-in 内容错误: %s", data)
	}
	if len(calls) != 1 || !strings.Contains(calls[0], "restart systemd-resolved") {
		t.Fatalf("应重启 systemd-resolved，实际 %v", calls)
	}
	if err := RestoreSystemDNS(state); err != nil {
		t.Fatalf("RestoreSystemDNS: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dropinDir, resolvedDropinName)); !os.IsNotExist(err) {
		t.Fatalf("drop-in 未删除: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("恢复后应再次重启 resolved，实际 %v", calls)
	}
}

func TestResolvedDropinRestartFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	dropinDir := filepath.Join(dir, "resolved.conf.d")
	if err := os.MkdirAll(dropinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dropin := filepath.Join(dropinDir, resolvedDropinName)
	original := "[Resolve]\nDNS=9.9.9.9\n"
	if err := os.WriteFile(dropin, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	previousDir, previousState, previousSystemctl := resolvedDropinDir, resolvedStateFn, systemctlFn
	resolvedDropinDir = dropinDir
	resolvedStateFn = func() bool { return true }
	systemctlFn = func(args ...string) error { return errors.New("boom") }
	defer func() {
		resolvedDropinDir, resolvedStateFn, systemctlFn = previousDir, previousState, previousSystemctl
	}()

	state := filepath.Join(dir, "dns-state.json")
	if err := SetSystemDNS("127.0.0.1:53", state); err == nil {
		t.Fatal("重启失败必须返回错误")
	}
	data, err := os.ReadFile(dropin)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("重启失败必须回滚 drop-in，实际 %s", data)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("失败后不应留下状态文件")
	}
}

func TestResolvedDropinVerificationFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	dropinDir := filepath.Join(dir, "resolved.conf.d")
	if err := os.MkdirAll(dropinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dropin := filepath.Join(dropinDir, resolvedDropinName)
	original := "[Resolve]\nDNS=9.9.9.9\n"
	if err := os.WriteFile(dropin, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	previousDir, previousState, previousSystemctl, previousResolvectl := resolvedDropinDir, resolvedStateFn, systemctlFn, resolvectlFn
	resolvedDropinDir = dropinDir
	resolvedStateFn = func() bool { return true }
	systemctlFn = func(args ...string) error { return nil }
	resolvectlFn = func() (string, error) {
		return "Global:\nLink 2 (eth0): 10.0.0.1\n", nil
	}
	defer func() {
		resolvedDropinDir, resolvedStateFn, systemctlFn, resolvectlFn = previousDir, previousState, previousSystemctl, previousResolvectl
	}()

	state := filepath.Join(dir, "dns-state.json")
	if err := SetSystemDNS("127.0.0.1:53", state); err == nil {
		t.Fatal("resolved 未采用 127.0.0.1 时必须返回错误，不能伪报已接管")
	}
	data, err := os.ReadFile(dropin)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("校验失败必须回滚 drop-in，实际 %s", data)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("校验失败后不应留下状态文件")
	}
}

func TestResolvedDropinCreatesReadableDir(t *testing.T) {
	dir := t.TempDir()
	dropinDir := filepath.Join(dir, "resolved.conf.d")
	previousDir, previousState, previousSystemctl, previousResolvectl := resolvedDropinDir, resolvedStateFn, systemctlFn, resolvectlFn
	resolvedDropinDir = dropinDir
	resolvedStateFn = func() bool { return true }
	systemctlFn = func(args ...string) error { return nil }
	resolvectlFn = func() (string, error) {
		return "Global: 127.0.0.1\n", nil
	}
	oldUmask := syscall.Umask(0o077)
	defer func() {
		syscall.Umask(oldUmask)
		resolvedDropinDir, resolvedStateFn, systemctlFn, resolvectlFn = previousDir, previousState, previousSystemctl, previousResolvectl
	}()

	if err := SetSystemDNS("127.0.0.1:53", filepath.Join(dir, "dns-state.json")); err != nil {
		t.Fatalf("SetSystemDNS: %v", err)
	}
	info, err := os.Stat(dropinDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("drop-in 目录权限必须为 0755（resolved 以 systemd-resolve 用户读取），实际 %o", got)
	}
}

func TestResolvConfSymlinkIsUnsupported(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "stub-resolv.conf")
	if err := os.WriteFile(target, []byte("nameserver 127.0.0.53\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "resolv.conf")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	previousPath, previousResolved := resolvConfPath, resolvedStateFn
	resolvConfPath = link
	resolvedStateFn = func() bool { return false }
	defer func() { resolvConfPath, resolvedStateFn = previousPath, previousResolved }()
	if err := SetSystemDNS("127.0.0.1:53", filepath.Join(dir, "state.json")); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatalf("resolved 管理的符号链接应返回 ErrUnsupported，实际 %v", err)
	}
}
