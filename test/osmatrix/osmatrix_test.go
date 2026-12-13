// Package osmatrix 在真实操作系统上验证 axivow-agent 二进制的跨平台行为。
//
// 它覆盖：版本输出、Claude Code Hook 的 stdin→spool 路径、Claude Code
// 接入的安装/卸载，以及（仅在 AXIVOW_OSMATRIX_SERVICE=1 时）launchd、
// systemd、Windows SCM 三种系统服务生命周期。服务测试会写系统配置，
// 只允许在 CI 的一次性 runner 或专用 VM 上运行。
package osmatrix

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	serviceEnv       = "AXIVOW_OSMATRIX_SERVICE"
	defaultTimeout   = 120 * time.Second
	serviceWaitLimit = 30 * time.Second
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("获取工作目录失败: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("未找到包含 go.mod 的仓库根目录")
		}
		dir = parent
	}
}

func buildAgent(t *testing.T) string {
	t.Helper()
	name := "axivow-agent"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, "./agent/cmd/axivow-agent")
	cmd.Dir = repoRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建 axivow-agent 失败: %v\n%s", err, out)
	}
	return bin
}

// isolatedEnv 返回一个只指向临时 home 的子进程环境。
func isolatedEnv(t *testing.T) (home string, env []string) {
	t.Helper()
	home = t.TempDir()
	env = append(os.Environ(),
		"HOME="+home,
		"USERPROFILE="+home,
	)
	if runtime.GOOS == "windows" {
		env = append(env,
			"APPDATA="+filepath.Join(home, "AppData", "Roaming"),
			"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"),
		)
	}
	return home, env
}

func writeConfig(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "agent.yaml")
	yaml := fmt.Sprintf(`backend:
  offline: true
state:
  identity_dir: '%s'
  policy_cache_file: '%s'
  event_spool_file: '%s'
discovery:
  project_scan_depth: 0
integrations:
  codex:
    enabled: false
  cursor:
    enabled: false
  kilocode:
    enabled: false
  hermes:
    enabled: false
`,
		filepath.Join(dir, "identity"),
		filepath.Join(dir, "policy.json"),
		filepath.Join(dir, "events.jsonl"),
	)
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("写配置失败: %v", err)
	}
	return path
}

func runCmd(t *testing.T, dir string, env []string, stdin, name string, args ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func runAgent(t *testing.T, bin string, env []string, stdin string, args ...string) (string, string, error) {
	t.Helper()
	return runCmd(t, repoRoot(t), env, stdin, bin, args...)
}

func serviceEnabled() bool {
	return os.Getenv(serviceEnv) == "1"
}

// serviceTempDir 创建服务测试目录，并保证 root/SYSTEM 写入的文件能被清理。
// 不能用 t.TempDir：服务以 root 运行后，测试进程无权删除其创建的子目录。
func serviceTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "axivow-osmatrix-")
	if err != nil {
		t.Fatalf("创建服务测试目录失败: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatalf("放宽服务测试目录权限失败: %v", err)
	}
	t.Cleanup(func() {
		if runtime.GOOS == "windows" {
			_ = exec.Command("cmd", "/c", "rmdir", "/s", "/q", dir).Run()
			return
		}
		_ = exec.Command("sudo", "-n", "rm", "-rf", dir).Run()
	})
	return dir
}

func TestAgentVersion(t *testing.T) {
	bin := buildAgent(t)
	_, env := isolatedEnv(t)
	stdout, stderr, err := runAgent(t, bin, env, "", "version")
	if err != nil {
		t.Fatalf("version 失败: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Axivow Agent") {
		t.Fatalf("version 输出不符合预期: %q", stdout)
	}
}

func TestAgentClaudeCodeHookObserve(t *testing.T) {
	bin := buildAgent(t)
	home, env := isolatedEnv(t)
	cfg := writeConfig(t, home)
	spool := filepath.Join(home, "events.jsonl")
	payload := fmt.Sprintf(`{
  "session_id": "osmatrix-session",
  "hook_event_name": "PreToolUse",
  "tool_name": "Bash",
  "tool_use_id": "toolu_osmatrix",
  "tool_input": {"command": "echo osmatrix"},
  "cwd": %q,
  "permission_mode": "default"
}`, home)

	stdout, stderr, err := runAgent(t, bin, env, payload,
		"hook", "--agent", "claude-code", "--event", "PreToolUse",
		"--config", cfg, "--no-helper")
	if err != nil {
		t.Fatalf("hook 失败: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	text := string(data)
	if !strings.Contains(text, "PreToolUse") || !strings.Contains(text, "claude-code") {
		t.Fatalf("spool 缺少预期事件: %s", text)
	}
}

func TestAgentClaudeCodeInstallUninstall(t *testing.T) {
	bin := buildAgent(t)
	home, env := isolatedEnv(t)
	cfg := writeConfig(t, home)
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatalf("创建设置目录失败: %v", err)
	}
	userSettings := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo user-hook"}]}]}}`
	if err := os.WriteFile(settings, []byte(userSettings), 0o600); err != nil {
		t.Fatalf("写用户设置失败: %v", err)
	}

	stdout, stderr, err := runAgent(t, bin, env, "",
		"install", "--agent", "claude-code", "--config", cfg, "--settings", settings)
	if err != nil {
		t.Fatalf("install 失败: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	installed, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("读取安装后的设置失败: %v", err)
	}
	if !strings.Contains(string(installed), "axivow-agent") {
		t.Fatalf("安装后的设置缺少 Axivow hook: %s", installed)
	}
	if !strings.Contains(string(installed), "user-hook") {
		t.Fatalf("安装覆盖了用户 hook: %s", installed)
	}

	// 未授权的 uninstall 必须拒绝：端点卸载需要管理员权限和平台签发的授权，
	// 这里没有后端签名授权，只能验证拒绝路径；真正的移除语义由 adapter 单元
	// 测试（保留用户条目、只删自有 hook）覆盖。
	stdout, stderr, err = runAgent(t, bin, env, "",
		"uninstall", "--agent", "claude-code", "--config", cfg, "--settings", settings)
	if err == nil {
		t.Fatalf("未授权的 uninstall 应失败\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if !strings.Contains(stderr, "卸载需要系统管理员权限") {
		t.Fatalf("uninstall 拒绝原因不符: stderr=%s\nstdout=%s", stderr, stdout)
	}
	remaining, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("读取卸载后的设置失败: %v", err)
	}
	if !strings.Contains(string(remaining), "axivow-agent") {
		t.Fatalf("被拒绝的卸载不得移除 Axivow hook: %s", remaining)
	}
	if !strings.Contains(string(remaining), "user-hook") {
		t.Fatalf("卸载改动了用户 hook: %s", remaining)
	}
}

func TestAgentServiceLifecycle(t *testing.T) {
	if !serviceEnabled() {
		t.Skipf("%s 未设置为 1；服务测试只允许在一次性 runner 或专用 VM 上运行", serviceEnv)
	}
	if runtime.GOOS == "windows" {
		if !isAdmin() {
			t.Skip("Windows 服务测试需要管理员权限")
		}
		runWindowsServiceTest(t)
		return
	}
	switch runtime.GOOS {
	case "darwin":
		runLaunchdTest(t)
	case "linux":
		runSystemdTest(t)
	default:
		t.Skipf("未支持的服务管理器: %s", runtime.GOOS)
	}
}

func waitFor(t *testing.T, timeout time.Duration, what string, fn func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		ok, detail := fn()
		if ok {
			return
		}
		last = detail
		time.Sleep(time.Second)
	}
	t.Fatalf("等待 %s 超时: %s", what, last)
}

func runLaunchdTest(t *testing.T) {
	bin := buildAgent(t)
	dir := serviceTempDir(t)
	cfg := writeConfig(t, dir)
	label := fmt.Sprintf("com.axivow.osmatrix.%d", os.Getpid())
	plistPath := filepath.Join(dir, label+".plist")
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array><string>%s</string><string>run</string><string>--config</string><string>%s</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><false/>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, bin, cfg, filepath.Join(dir, "stdout.log"), filepath.Join(dir, "stderr.log"))
	if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
		t.Fatalf("写 plist 失败: %v", err)
	}
	installed := filepath.Join("/Library/LaunchDaemons", label+".plist")
	run := func(args ...string) (string, string) {
		out, errOut, err := runCmd(t, dir, os.Environ(), "", "sudo", append([]string{"-n"}, args...)...)
		if err != nil {
			t.Fatalf("sudo %v 失败: %v\nstdout=%s\nstderr=%s", args, err, out, errOut)
		}
		return out, errOut
	}
	run("cp", plistPath, installed)
	run("chown", "root:wheel", installed)
	run("chmod", "644", installed)
	t.Cleanup(func() {
		_, _, _ = runCmd(t, dir, os.Environ(), "", "sudo", "-n", "launchctl", "bootout", "system/"+label)
		_, _, _ = runCmd(t, dir, os.Environ(), "", "sudo", "-n", "rm", "-f", installed)
	})

	if out, errOut, err := runCmd(t, dir, os.Environ(), "", "sudo", "-n", "launchctl", "bootstrap", "system", installed); err != nil {
		t.Fatalf("bootstrap 失败: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	waitFor(t, serviceWaitLimit, "launchd 服务运行", func() (bool, string) {
		out, _, _ := runCmd(t, dir, os.Environ(), "", "sudo", "-n", "launchctl", "print", "system/"+label)
		return strings.Contains(out, "state = running"), out
	})
	stdout, _ := os.ReadFile(filepath.Join(dir, "stdout.log"))
	stderr, _ := os.ReadFile(filepath.Join(dir, "stderr.log"))
	t.Logf("launchd stdout=%s stderr=%s", stdout, stderr)
	run("launchctl", "kickstart", "-k", "system/"+label)
	run("launchctl", "bootout", "system/"+label)
}

func runSystemdTest(t *testing.T) {
	bin := buildAgent(t)
	dir := serviceTempDir(t)
	cfg := writeConfig(t, dir)
	unit := fmt.Sprintf("axivow-osmatrix-%d.service", os.Getpid())
	unitPath := filepath.Join("/etc/systemd/system", unit)
	content := fmt.Sprintf(`[Unit]
Description=Axivow OS matrix probe
After=network.target

[Service]
Type=simple
ExecStart=%s run --config %s
Restart=no

[Install]
WantedBy=multi-user.target
`, bin, cfg)
	local := filepath.Join(dir, unit)
	if err := os.WriteFile(local, []byte(content), 0o644); err != nil {
		t.Fatalf("写 unit 失败: %v", err)
	}
	sudo := func(args ...string) (string, string, error) {
		return runCmd(t, dir, os.Environ(), "", "sudo", append([]string{"-n"}, args...)...)
	}
	if out, errOut, err := sudo("cp", local, unitPath); err != nil {
		t.Fatalf("复制 unit 失败: %v\n%s\n%s", err, out, errOut)
	}
	t.Cleanup(func() {
		_, _, _ = sudo("systemctl", "stop", unit)
		_, _, _ = sudo("rm", "-f", unitPath)
		_, _, _ = sudo("systemctl", "daemon-reload")
	})
	if out, errOut, err := sudo("systemctl", "daemon-reload"); err != nil {
		t.Fatalf("daemon-reload 失败: %v\n%s\n%s", err, out, errOut)
	}
	if out, errOut, err := sudo("systemctl", "start", unit); err != nil {
		t.Fatalf("启动 systemd 服务失败: %v\n%s\n%s", err, out, errOut)
	}
	waitFor(t, serviceWaitLimit, "systemd 服务运行", func() (bool, string) {
		out, _, _ := sudo("systemctl", "is-active", unit)
		return strings.TrimSpace(out) == "active", out
	})
	journal, _, _ := sudo("journalctl", "-u", unit, "--no-pager", "-n", "30")
	t.Logf("systemd journal:\n%s", journal)
	if out, errOut, err := sudo("systemctl", "stop", unit); err != nil {
		t.Fatalf("停止 systemd 服务失败: %v\n%s\n%s", err, out, errOut)
	}
}

func isAdmin() bool {
	out, _, err := runCmdRaw("net", "session")
	return err == nil && strings.TrimSpace(out) != ""
}

func runCmdRaw(name string, args ...string) (string, string, error) {
	cmd := exec.Command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
