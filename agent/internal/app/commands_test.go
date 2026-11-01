package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// fakeProcessTable replaces the enumeration and termination seams with a
// synthetic process table. Unit tests therefore never enumerate or signal real
// processes; the returned slice records the PIDs the Kill Switch terminated.
func fakeProcessTable(t *testing.T, procs []platform.Process) *[]int {
	t.Helper()
	killed := &[]int{}
	prevEnumerate, prevTerminate := enumerateProcesses, terminatePID
	enumerateProcesses = func(context.Context) ([]platform.Process, error) { return procs, nil }
	terminatePID = func(pid int) error {
		*killed = append(*killed, pid)
		return nil
	}
	t.Cleanup(func() {
		enumerateProcesses, terminatePID = prevEnumerate, prevTerminate
	})
	return killed
}

// fakeSessionHomes replaces home discovery so session records come from a
// temporary directory instead of the real user homes.
func fakeSessionHomes(t *testing.T, homes ...string) {
	t.Helper()
	prev := sessionSearchHomes
	sessionSearchHomes = func(*App) []string { return homes }
	t.Cleanup(func() { sessionSearchHomes = prev })
}

func newTestApp() *App {
	return &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// proc builds one synthetic process entry. The executable basename drives
// product matching.
func proc(pid, ppid int, name string) platform.Process {
	return platform.Process{PID: pid, PPID: ppid, Name: name, Executable: "/usr/local/bin/" + name}
}

// recordSessionPID writes a hook-kind session record. It bypasses the
// production writer on purpose: RecordSessionPID enumerates the real process
// table, while these tests only use synthetic tables.
func recordSessionPID(t *testing.T, home, sessionID, product string, pid int) {
	t.Helper()
	writeRawSessionRecord(t, home, sessionID, map[string]any{
		"session_id":  sessionID,
		"product":     product,
		"pid":         pid,
		"pid_kind":    agentruntime.PIDKindHook,
		"observed_at": time.Now().UTC(),
	})
}

// recordClientSessionPID writes an already resolved client-kind session record,
// as RecordSessionPID does when it finds a product client at hook time.
func recordClientSessionPID(t *testing.T, home, sessionID, product string, pid int) {
	t.Helper()
	writeRawSessionRecord(t, home, sessionID, map[string]any{
		"session_id":  sessionID,
		"product":     product,
		"pid":         pid,
		"pid_kind":    agentruntime.PIDKindClient,
		"observed_at": time.Now().UTC(),
	})
}

// writeRawSessionRecord writes a session record by hand so tests can control
// fields the production writer always fills (observed_at, missing product).
func writeRawSessionRecord(t *testing.T, home, sessionID string, rec map[string]any) {
	t.Helper()
	dir := filepath.Join(home, ".axivow", "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(sessionID))
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:8])+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// depthChain returns hook → … → client where the client sits exactly depth PPID
// levels above the hook. The hook is the axivow-agent binary in hook mode.
func depthChain(depth int, clientName string) ([]platform.Process, int) {
	startPID := 500000
	procs := make([]platform.Process, 0, depth+1)
	pid := startPID
	procs = append(procs, proc(pid, pid-10, "axivow-agent"))
	for d := 1; d < depth; d++ {
		pid -= 10
		procs = append(procs, proc(pid, pid-10, "axivow-agent"))
	}
	pid -= 10
	procs = append(procs, proc(pid, pid-10, clientName))
	return procs, startPID
}

func TestKillSessionProcessResolvesCodexClientThroughPPID(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordSessionPID(t, home, "codex-sess", agentruntime.ProductCodex, 4100)
	killed := fakeProcessTable(t, []platform.Process{
		proc(4100, 4090, "axivow-agent"), // hook
		proc(4090, 4080, "sh"),           // 中间 shell
		proc(4080, 4070, "codex"),        // 真正的 Codex 客户端
		proc(4070, 1, "launchd"),
	})

	count, err := newTestApp().killSessionProcess("", "codex-sess")
	if err != nil {
		t.Fatalf("killSessionProcess: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, 期望 1", count)
	}
	if !reflect.DeepEqual(*killed, []int{4080}) {
		t.Fatalf("终止了 %v，期望只终止 codex 客户端 4080", *killed)
	}
}

func TestKillSessionProcessResolvesClaudeClientThroughPPID(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordSessionPID(t, home, "claude-sess", agentruntime.ProductClaudeCode, 5100)
	killed := fakeProcessTable(t, []platform.Process{
		proc(5100, 5090, "axivow-agent"),
		proc(5090, 5080, "sh"),
		proc(5080, 1, "claude"),
	})

	count, err := newTestApp().killSessionProcess("", "claude-sess")
	if err != nil {
		t.Fatalf("killSessionProcess: %v", err)
	}
	if count != 1 || !reflect.DeepEqual(*killed, []int{5080}) {
		t.Fatalf("count = %d, 终止了 %v，期望只终止 claude 客户端 5080", count, *killed)
	}
}

func TestKillSessionProcessProductFilterMismatchDoesNotKill(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordSessionPID(t, home, "codex-sess", agentruntime.ProductCodex, 4100)
	killed := fakeProcessTable(t, []platform.Process{
		proc(4100, 4090, "axivow-agent"),
		proc(4090, 4080, "sh"),
		proc(4080, 4070, "codex"),
	})

	count, err := newTestApp().killSessionProcess(agentruntime.ProductClaudeCode, "codex-sess")
	if err == nil {
		t.Fatal("产品不匹配时应返回明确错误")
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("产品不匹配时不应终止任何进程：count=%d killed=%v", count, *killed)
	}
}

func TestKillSessionProcessExpiredRecordDoesNotKill(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	writeRawSessionRecord(t, home, "old-sess", map[string]any{
		"session_id":  "old-sess",
		"product":     agentruntime.ProductCodex,
		"pid":         4100,
		"pid_kind":    agentruntime.PIDKindHook,
		"observed_at": time.Now().Add(-11 * time.Minute).UTC(),
	})
	killed := fakeProcessTable(t, []platform.Process{
		proc(4100, 4090, "axivow-agent"),
		proc(4090, 4080, "sh"),
		proc(4080, 4070, "codex"),
	})

	count, err := newTestApp().killSessionProcess("", "old-sess")
	if err == nil {
		t.Fatal("过期记录应返回明确错误")
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("过期记录不应终止进程：count=%d killed=%v", count, *killed)
	}
}

func TestKillSessionProcessMissingPIDDoesNotKill(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordSessionPID(t, home, "gone-sess", agentruntime.ProductCodex, 4199)
	killed := fakeProcessTable(t, []platform.Process{
		proc(4090, 4080, "sh"),
		proc(4080, 4070, "codex"),
	})

	count, err := newTestApp().killSessionProcess("", "gone-sess")
	if err == nil {
		t.Fatal("记录 PID 不在进程表时应返回明确错误")
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("记录 PID 不存在时不应回退终止其他进程：count=%d killed=%v", count, *killed)
	}
}

func TestKillSessionProcessUnknownProductDoesNotKill(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordSessionPID(t, home, "odd-sess", "unknown-product", 4100)
	killed := fakeProcessTable(t, []platform.Process{
		proc(4100, 4090, "axivow-agent"),
		proc(4090, 4080, "sh"),
		proc(4080, 4070, "codex"),
	})

	count, err := newTestApp().killSessionProcess("", "odd-sess")
	if err == nil {
		t.Fatal("未知产品应返回明确错误")
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("未知产品不应终止任何进程：count=%d killed=%v", count, *killed)
	}
}

func TestKillSessionProcessNoClientAncestorDoesNotKill(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordSessionPID(t, home, "shell-sess", agentruntime.ProductCodex, 6100)
	killed := fakeProcessTable(t, []platform.Process{
		proc(6100, 6090, "axivow-agent"),
		proc(6090, 6080, "sh"),
		proc(6080, 1, "zsh"),
	})

	count, err := newTestApp().killSessionProcess("", "shell-sess")
	if err == nil {
		t.Fatal("找不到客户端祖先进程时应返回明确错误")
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("找不到客户端时不得回退终止 hook/shell：count=%d killed=%v", count, *killed)
	}
}

func TestKillSessionProcessDepthLimit(t *testing.T) {
	cases := []struct {
		name  string
		depth int
		kills []int
	}{
		{name: "8 层内可解析", depth: 8, kills: []int{499920}},
		{name: "超过 8 层不解析", depth: 9, kills: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			fakeSessionHomes(t, home)
			recordSessionPID(t, home, "deep-sess", agentruntime.ProductCodex, 500000)
			procs, _ := depthChain(tc.depth, "codex")
			killed := fakeProcessTable(t, procs)

			count, err := newTestApp().killSessionProcess("", "deep-sess")
			if tc.kills == nil {
				if err == nil || count != 0 || len(*killed) != 0 {
					t.Fatalf("超过深度上限时应报错且不终止：count=%d err=%v killed=%v", count, err, *killed)
				}
				return
			}
			if err != nil {
				t.Fatalf("killSessionProcess: %v", err)
			}
			if !reflect.DeepEqual(*killed, tc.kills) {
				t.Fatalf("终止了 %v，期望 %v", *killed, tc.kills)
			}
		})
	}
}

func TestKillSessionProcessUsesResolvedClientRecord(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	// hook 观测时已解析出客户端 PID；终止时进程表里只剩客户端，PPID 链已断。
	recordClientSessionPID(t, home, "resolved-sess", agentruntime.ProductCodex, 9080)
	killed := fakeProcessTable(t, []platform.Process{
		proc(9080, 9070, "codex"),
	})

	count, err := newTestApp().killSessionProcess("", "resolved-sess")
	if err != nil {
		t.Fatalf("killSessionProcess: %v", err)
	}
	if count != 1 || !reflect.DeepEqual(*killed, []int{9080}) {
		t.Fatalf("count=%d killed=%v，期望直接终止记录的客户端 9080", count, *killed)
	}
}

func TestKillSessionProcessClientRecordProductMismatchDoesNotKill(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordClientSessionPID(t, home, "reused-sess", agentruntime.ProductCodex, 9080)
	// 记录的 PID 已被无关进程复用：产品 basename 校验必须拦住。
	killed := fakeProcessTable(t, []platform.Process{
		proc(9080, 1, "sh"),
	})

	count, err := newTestApp().killSessionProcess("", "reused-sess")
	if err == nil {
		t.Fatal("client 记录的产品校验失败时应返回明确错误")
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("产品不匹配时不应终止进程：count=%d killed=%v", count, *killed)
	}
}

func TestKillSessionProcessLegacyRecordDefaultsToClaude(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	writeRawSessionRecord(t, home, "legacy-sess", map[string]any{
		"session_id":  "legacy-sess",
		"pid":         7100,
		"observed_at": time.Now().UTC(),
	})
	killed := fakeProcessTable(t, []platform.Process{
		proc(7100, 7090, "axivow-agent"),
		proc(7090, 7080, "sh"),
		proc(7080, 1, "claude"),
	})

	count, err := newTestApp().killSessionProcess("", "legacy-sess")
	if err != nil {
		t.Fatalf("历史记录应按 claude-code 兼容: %v", err)
	}
	if count != 1 || !reflect.DeepEqual(*killed, []int{7080}) {
		t.Fatalf("count=%d killed=%v，期望终止 claude 客户端 7080", count, *killed)
	}
}

func TestKillManagedProcessesCoversBothProducts(t *testing.T) {
	killed := fakeProcessTable(t, []platform.Process{
		proc(88000001, 1, "claude"),
		proc(88000002, 1, "codex"),
		proc(88000003, 1, "node"),
		proc(88000004, 1, "axivow-agent"),
		proc(1, 0, "claude"), // PID 1 永不终止
	})

	count, err := newTestApp().killManagedProcesses([]string{
		agentruntime.ProductClaudeCode,
		agentruntime.ProductCodex,
	})
	if err != nil {
		t.Fatalf("killManagedProcesses: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, 期望 2", count)
	}
	want := []int{88000001, 88000002}
	if !reflect.DeepEqual(*killed, want) {
		t.Fatalf("终止了 %v，期望 %v", *killed, want)
	}
}

func TestKillManagedProcessesSkipsAgentItself(t *testing.T) {
	self := os.Getpid()
	killed := fakeProcessTable(t, []platform.Process{
		// 即使自身可执行文件叫 claude 也不终止自己。
		{PID: self, PPID: 1, Name: "claude", Executable: "/usr/local/bin/claude"},
		proc(88000011, 1, "codex"),
	})

	count, err := newTestApp().killManagedProcesses([]string{
		agentruntime.ProductClaudeCode,
		agentruntime.ProductCodex,
	})
	if err != nil {
		t.Fatalf("killManagedProcesses: %v", err)
	}
	if count != 1 || !reflect.DeepEqual(*killed, []int{88000011}) {
		t.Fatalf("count=%d killed=%v，期望只终止 codex 客户端", count, *killed)
	}
}

// TestKillManagedProcessesRejectsUnknownProduct：未知产品在枚举/终止任何进程之前
// 就以明确错误拒绝，绝不退化为“匹配所有进程”。
func TestKillManagedProcessesRejectsUnknownProduct(t *testing.T) {
	killed := fakeProcessTable(t, []platform.Process{
		proc(88000021, 1, "claude"),
		proc(88000022, 1, "codex"),
	})

	count, err := newTestApp().killManagedProcesses([]string{"unknown-product"})
	if err == nil {
		t.Fatal("未知产品应返回明确错误")
	}
	if !strings.Contains(err.Error(), "unknown-product") {
		t.Fatalf("错误应包含未知产品 ID，得到 %v", err)
	}
	if count != 0 || len(*killed) != 0 {
		t.Fatalf("未知产品不应终止任何进程：count=%d killed=%v", count, *killed)
	}
}

func TestResolveProductProcessHandlesCycle(t *testing.T) {
	procs := []platform.Process{
		proc(100, 200, "sh"),
		proc(200, 100, "zsh"),
	}
	if _, ok := agentruntime.ResolveProductProcess(procs, 100, agentruntime.ProductCodex, 8); ok {
		t.Fatal("PPID 成环时不应解析出进程")
	}
}

func TestProcessMatcherFor(t *testing.T) {
	cases := []struct {
		product string
		name    string
		want    bool
	}{
		{agentruntime.ProductClaudeCode, "Claude", true},
		{agentruntime.ProductClaudeCode, "claude-code", true},
		{agentruntime.ProductClaudeCode, "codex", false},
		{agentruntime.ProductCodex, "codex", true},
		{agentruntime.ProductCodex, "Codex", true},
		{agentruntime.ProductCodex, "claude", false},
		{agentruntime.ProductHermes, "hermes", true},
		{agentruntime.ProductHermes, "hermes-agent", true},
		{agentruntime.ProductHermes, "Hermes", true},
		{agentruntime.ProductHermes, "sleep", false},
		{agentruntime.ProductHermes, "axivow-agent", false},
		{agentruntime.ProductHermes, "", false},
		{"HERMES", "hermes", true},
		{"unknown-product", "claude", false},
		{"", "codex", false},
	}
	for _, tc := range cases {
		match := ProcessMatcherFor(tc.product)
		if got := match(proc(10, 1, tc.name)); got != tc.want {
			t.Fatalf("ProcessMatcherFor(%q)(%q) = %v, 期望 %v", tc.product, tc.name, got, tc.want)
		}
	}
	// 可执行文件路径为空时退回 Name 匹配。
	match := ProcessMatcherFor(agentruntime.ProductCodex)
	if !match(platform.Process{PID: 10, PPID: 1, Name: "codex"}) {
		t.Fatal("Executable 为空时应按 Name 匹配")
	}
}

// TestProcessMatcherForUnknownProduct 验证合并后的 API 对未知产品返回永不匹配的
// 匹配器（而不是 nil，调用方会直接调用它）；未知产品绝不能匹配任何进程。
func TestProcessMatcherForUnknownProduct(t *testing.T) {
	processes := []platform.Process{
		{PID: 10, PPID: 1, Executable: "/usr/local/bin/claude"},
		{PID: 11, PPID: 1, Executable: "/usr/local/bin/codex"},
		{PID: 12, PPID: 1, Executable: "/usr/local/bin/hermes"},
	}
	for _, product := range []string{"", "  ", "openclaw", "unknown-product"} {
		matcher := ProcessMatcherFor(product)
		if matcher == nil {
			t.Fatalf("ProcessMatcherFor(%q) 不应为 nil（调用方直接调用）", product)
		}
		for _, p := range processes {
			if matcher(p) {
				t.Fatalf("未知产品 %q 不得匹配 %q", product, p.Executable)
			}
		}
	}
}

// TestEndpointMatchersCoverRegisteredProducts 验证端点级 kill 的默认产品集合与
// 匹配器对齐，覆盖全部已知产品（包括 Hermes）。用合成进程表，不枚举真实进程。
func TestEndpointMatchersCoverRegisteredProducts(t *testing.T) {
	covered := make(map[string]bool, len(killSwitchProductIDs))
	for _, product := range killSwitchProductIDs {
		covered[product] = true
	}
	for _, product := range []string{
		agentruntime.ProductClaudeCode, agentruntime.ProductCodex,
		agentruntime.ProductCursor, agentruntime.ProductQoder,
		agentruntime.ProductQoderCN, agentruntime.ProductHermes,
	} {
		if !covered[product] {
			t.Fatalf("端点级 kill 未覆盖产品 %s", product)
		}
	}
	killed := fakeProcessTable(t, []platform.Process{
		proc(88000101, 1, "claude"),
		proc(88000102, 1, "codex"),
		proc(88000103, 1, "cursor"),
		proc(88000104, 1, "qoder"),
		proc(88000105, 1, "hermes"),
		proc(88000106, 1, "node"),
	})
	count, err := newTestApp().killManagedProcesses(killSwitchProductIDs)
	if err != nil {
		t.Fatalf("killManagedProcesses: %v", err)
	}
	if count != 5 {
		t.Fatalf("终止进程数 = %d，期望 5", count)
	}
	want := []int{88000101, 88000102, 88000103, 88000104, 88000105}
	if !reflect.DeepEqual(*killed, want) {
		t.Fatalf("终止了 %v，期望 %v", *killed, want)
	}
}

// TestKillSessionHermesProcess 验证 Hermes 会话记录的 PID 可以被按会话终止。
func TestKillSessionHermesProcess(t *testing.T) {
	requireUnixProcessControl(t)
	home := t.TempDir()
	fakeSessionHomes(t, home)
	fake := startFakeProcess(t, t.TempDir(), "hermes-fake")
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, "sess-hermes", agentruntime.ProductHermes, fake.cmd.Process.Pid, agentruntime.PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	count, err := newTestApp().killSessionProcess("", "sess-hermes")
	if err != nil {
		t.Fatalf("killSessionProcess: %v", err)
	}
	if count != 1 {
		t.Fatalf("终止进程数 = %d，期望 1", count)
	}
	if !fake.exitedWithin(5 * time.Second) {
		t.Fatal("Hermes 会话进程在 5 秒内未退出")
	}
}

// TestKillSessionSkipsNonHermesProcess 验证产品校验：Hermes 记录指向非 Hermes
// 进程时不得误杀。
func TestKillSessionSkipsNonHermesProcess(t *testing.T) {
	requireUnixProcessControl(t)
	home := t.TempDir()
	fakeSessionHomes(t, home)
	fake := startFakeProcess(t, t.TempDir(), "sleep-helper")
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, "sess-hermes", agentruntime.ProductHermes, fake.cmd.Process.Pid, agentruntime.PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	count, err := newTestApp().killSessionProcess("", "sess-hermes")
	if err == nil {
		t.Fatal("未解析出 Hermes 客户端时应返回明确错误")
	}
	if count != 0 {
		t.Fatalf("终止进程数 = %d，期望 0（非 Hermes 进程不得误杀）", count)
	}
	if err := fake.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("非 Hermes 进程已被终止: %v", err)
	}
}

// TestKillSessionRejectsUnknownProduct 验证未知产品返回明确错误，而不是静默跳过
// 或退化为端点级终止。
func TestKillSessionRejectsUnknownProduct(t *testing.T) {
	home := t.TempDir()
	fakeSessionHomes(t, home)
	writeRawSessionRecord(t, home, "sess-unknown", map[string]any{
		"session_id":  "sess-unknown",
		"product":     "openclaw",
		"pid":         4242,
		"pid_kind":    agentruntime.PIDKindHook,
		"observed_at": time.Now().UTC(),
	})
	killed := fakeProcessTable(t, nil)
	_, err := newTestApp().killSessionProcess("", "sess-unknown")
	if err == nil {
		t.Fatal("未知产品应返回错误")
	}
	if !strings.Contains(err.Error(), "openclaw") {
		t.Fatalf("错误应包含未知产品 ID，得到 %v", err)
	}
	if len(*killed) != 0 {
		t.Fatalf("未知产品不应终止任何进程：killed=%v", *killed)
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
