package app

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestProcessMatcherFor(t *testing.T) {
	cases := []struct {
		name      string
		product   string
		proc      platform.Process
		wantMatch bool
	}{
		{"claude path", "claude-code", platform.Process{Executable: "/usr/local/bin/claude"}, true},
		{"claude name fallback", "claude-code", platform.Process{Name: "Claude"}, true},
		{"codex path", "codex", platform.Process{Executable: "/usr/local/bin/codex"}, true},
		{"hermes path", "hermes", platform.Process{Executable: "/Users/kye/.local/bin/hermes"}, true},
		{"hermes name fallback", "hermes", platform.Process{Name: "hermes-agent"}, true},
		{"hermes product case", "HERMES", platform.Process{Executable: "/usr/local/bin/hermes"}, true},
		{"hermes vs sleep", "hermes", platform.Process{Executable: "/bin/sleep"}, false},
		{"codex vs sleep", "codex", platform.Process{Executable: "/bin/sleep"}, false},
		{"claude vs sleep", "claude-code", platform.Process{Executable: "/bin/sleep"}, false},
		{"hermes vs agent itself", "hermes", platform.Process{Executable: "/opt/axivow/axivow-agent"}, false},
		{"empty process", "hermes", platform.Process{}, false},
	}
	for _, c := range cases {
		matcher := ProcessMatcherFor(c.product)
		if matcher == nil {
			t.Fatalf("%s: ProcessMatcherFor(%q) 不应为 nil", c.name, c.product)
		}
		if got := matcher(c.proc); got != c.wantMatch {
			t.Fatalf("%s: matcher=%v，期望 %v", c.name, got, c.wantMatch)
		}
	}
}

func TestProcessMatcherForUnknownProduct(t *testing.T) {
	for _, product := range []string{"", "openclaw", "  "} {
		if matcher := ProcessMatcherFor(product); matcher != nil {
			t.Fatalf("未知产品 %q 不应返回匹配器", product)
		}
	}
}

// TestEndpointMatchersCoverRegisteredProducts 验证端点级 kill 会覆盖所有已注册产品，
// 包括 Hermes。只测试匹配器组合，不枚举真实系统进程，避免误杀测试机上的进程。
func TestEndpointMatchersCoverRegisteredProducts(t *testing.T) {
	registry := integration.NewRegistry()
	for _, id := range []string{"claude-code", "codex", "hermes"} {
		if err := registry.Register(productStubAdapter{id: id}); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{logger: slog.Default(), config: config.Config{}, adapters: registry}
	matchers := a.processMatchers()
	if len(matchers) != 3 {
		t.Fatalf("端点级匹配器数 = %d，期望 3", len(matchers))
	}
	processes := map[string]platform.Process{
		"claude-code": {Executable: "/usr/local/bin/claude"},
		"codex":       {Executable: "/usr/local/bin/codex"},
		"hermes":      {Executable: "/usr/local/bin/hermes"},
	}
	for product, proc := range processes {
		if !matchesAnyProcess(matchers, proc) {
			t.Fatalf("端点级 kill 未覆盖 %s", product)
		}
	}
	if matchesAnyProcess(matchers, platform.Process{Executable: "/usr/bin/python3"}) {
		t.Fatal("端点级 kill 不应匹配无关进程")
	}
}

// TestKillSessionHermesProcess 验证 Hermes 会话记录的 PID 可以被按会话终止。
func TestKillSessionHermesProcess(t *testing.T) {
	requireUnixProcessControl(t)
	tmp := t.TempDir()
	proc := startFakeProcess(t, tmp, "hermes-fake")
	home := filepath.Join(tmp, "alice")
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, "sess-hermes", "hermes", proc.cmd.Process.Pid); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	a := &App{
		logger: slog.Default(),
		config: config.Config{Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(tmp, "*")}},
	}
	count, err := a.killSessionProcess("sess-hermes")
	if err != nil {
		t.Fatalf("killSessionProcess: %v", err)
	}
	if count != 1 {
		t.Fatalf("终止进程数 = %d，期望 1", count)
	}
	if !proc.exitedWithin(5 * time.Second) {
		t.Fatal("Hermes 会话进程在 5 秒内未退出")
	}
}

// TestKillSessionSkipsNonHermesProcess 验证产品校验：Hermes 记录指向非 Hermes
// 进程时不得误杀。
func TestKillSessionSkipsNonHermesProcess(t *testing.T) {
	requireUnixProcessControl(t)
	tmp := t.TempDir()
	proc := startFakeProcess(t, tmp, "sleep-helper")
	home := filepath.Join(tmp, "alice")
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, "sess-hermes", "hermes", proc.cmd.Process.Pid); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	a := &App{
		logger: slog.Default(),
		config: config.Config{Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(tmp, "*")}},
	}
	count, err := a.killSessionProcess("sess-hermes")
	if err != nil {
		t.Fatalf("killSessionProcess: %v", err)
	}
	if count != 0 {
		t.Fatalf("终止进程数 = %d，期望 0（非 Hermes 进程不得误杀）", count)
	}
	if err := proc.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("非 Hermes 进程已被终止: %v", err)
	}
}

// TestKillSessionRejectsUnknownProduct 验证未知产品返回明确错误，而不是静默跳过
// 或退化为端点级终止。
func TestKillSessionRejectsUnknownProduct(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "alice")
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, "sess-unknown", "openclaw", 4242); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	a := &App{
		logger: slog.Default(),
		config: config.Config{Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(tmp, "*")}},
	}
	_, err := a.killSessionProcess("sess-unknown")
	if err == nil {
		t.Fatal("未知产品应返回错误")
	}
	if !strings.Contains(err.Error(), "openclaw") {
		t.Fatalf("错误应包含未知产品 ID，得到 %v", err)
	}
}

func requireUnixProcessControl(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有 SIGTERM/Signal(0) 语义，进程级用例只在 Unix 上运行")
	}
}

// fakeProcessEnv 让复制出的测试二进制只作为长驻进程运行，不执行任何测试。
// macOS 会以代码签名无效为由杀掉复制的系统二进制，因此不能复制 /bin/sleep。
const fakeProcessEnv = "AXIVOW_TEST_FAKE_PROCESS"

func init() {
	if os.Getenv(fakeProcessEnv) == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

// fakeProcess 是被测试启动的临时可执行进程。Wait 在后台执行，kill 后进程会被
// 及时回收，避免僵尸进程让 Signal(0) 一直成功。
type fakeProcess struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *fakeProcess) exitedWithin(d time.Duration) bool {
	select {
	case <-p.done:
		return true
	case <-time.After(d):
		return false
	}
}

// startFakeProcess 把当前测试二进制复制为指定 basename 的可执行文件并启动它，
// 用于验证按产品匹配可执行文件名。复制后的 Go 二进制在 macOS 上仍可运行，且
// basename 由测试控制。进程由测试启动并负责清理。
func startFakeProcess(t *testing.T, dir, name string) *fakeProcess {
	t.Helper()
	data, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatalf("读取测试二进制: %v", err)
	}
	exe := filepath.Join(dir, name)
	if err := os.WriteFile(exe, data, 0o755); err != nil {
		t.Fatalf("写入临时可执行文件: %v", err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), fakeProcessEnv+"=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动临时进程: %v", err)
	}
	proc := &fakeProcess{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(proc.done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-proc.done
	})
	return proc
}
