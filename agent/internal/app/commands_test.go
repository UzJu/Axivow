package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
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

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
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

// --- capability gate tests ---

// newCommandTestApp builds an App whose platform public key is a throwaway
// temp-file key, so command signature verification works without touching the
// real identity directory.
func newCommandTestApp(t *testing.T) (*App, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成 ed25519 密钥: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("编码公钥: %v", err)
	}
	dir := t.TempDir()
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if err := os.WriteFile(filepath.Join(dir, "policy_public_key.pem"), pemBytes, 0o600); err != nil {
		t.Fatalf("写测试公钥: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "organization.id"), []byte("org-test"), 0o600); err != nil {
		t.Fatalf("写测试组织: %v", err)
	}
	app := &App{
		logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		config:         config.Config{State: config.StateConfig{IdentityDir: dir}},
		installationID: "inst-1",
		endpointID:     "ep-1",
	}
	return app, priv
}

// signCommandForTest signs commands with the payload version the Agent will
// require. Legacy commands (no v3 field) keep v1/v2; any v3 field triggers the
// v3 payload, with missing v3 bindings filled in so tests focus on behavior.
func signCommandForTest(t *testing.T, priv ed25519.PrivateKey, cmd *agentv1.ControlCommand) {
	t.Helper()
	if commandHasV3Fields(cmd) {
		now := time.Now()
		if cmd.OrganizationId == "" {
			cmd.OrganizationId = "org-test"
		}
		if cmd.InstallationId == "" {
			cmd.InstallationId = "inst-1"
		}
		if cmd.IssuedAtUnixNano == 0 {
			cmd.IssuedAtUnixNano = now.UnixNano()
		}
		if cmd.ExpiresAtUnixNano == 0 {
			cmd.ExpiresAtUnixNano = now.Add(time.Hour).UnixNano()
		}
		if cmd.Nonce == "" {
			cmd.Nonce = "nonce-" + cmd.CommandId
		}
		cmd.ParamsHash = commandParamsHash(cmd.Parameters)
		cmd.KeyId = commandPublicKeyID(priv.Public().(ed25519.PublicKey))
		cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
		return
	}
	params := canonicalCommandParams(cmd)
	var payload []byte
	if params == "" {
		payload = []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
	} else {
		payload = []byte(fmt.Sprintf("axivow-command-v2\n%s\n%d\n%d\n%s\n%d\n%s\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason, params))
	}
	cmd.Signature = ed25519.Sign(priv, payload)
}

// stubAdapterCapabilities replaces the command-time adapter probe. The map is
// keyed by product ID; products absent from the map are not registered.
func stubAdapterCapabilities(t *testing.T, caps map[string][]adapter.Capability) {
	t.Helper()
	prev := commandAdapterCapabilities
	commandAdapterCapabilities = func(_ *App, product string) ([]adapter.Capability, bool) {
		c, ok := caps[strings.ToLower(product)]
		return c, ok
	}
	t.Cleanup(func() { commandAdapterCapabilities = prev })
}

// stubPlatformProcessCapability overrides the platform probe for one state.
func stubPlatformProcessCapability(t *testing.T, state platform.State) {
	t.Helper()
	prev := platformCapabilitiesForOS
	platformCapabilitiesForOS = func(string) []platform.Capability {
		return []platform.Capability{{Name: platform.CapabilityProcessEnumerate, State: state}}
	}
	t.Cleanup(func() { platformCapabilitiesForOS = prev })
}

func TestHandleCommandRejectsUnregisteredProductAsUnsupported(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "not-a-product"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "not-a-product") {
		t.Fatalf("unsupported_reason = %q, want product id", result.UnsupportedReason)
	}
	if result.Evidence == nil || result.Evidence.EvidenceType != "capability_gate" {
		t.Fatalf("evidence = %+v, want capability_gate", result.Evidence)
	}
	if result.DeliveredStatus != agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED {
		t.Fatalf("delivered_status = %v, want NOT_DELIVERED", result.DeliveredStatus)
	}
	if len(*killed) != 0 {
		t.Fatalf("能力校验失败时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandRejectsUnsupportedPlatformCapability(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateUnsupported)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, platform.CapabilityProcessEnumerate) {
		t.Fatalf("unsupported_reason = %q, want %s", result.UnsupportedReason, platform.CapabilityProcessEnumerate)
	}
	if len(*killed) != 0 {
		t.Fatalf("平台能力不支持时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandSessionKillHonorsAdapterDeclaration(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilityUnsupported, Reason: "hook 进程无可终止会话"}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "kill:session") {
		t.Fatalf("unsupported_reason = %q, want kill:session", result.UnsupportedReason)
	}
	if len(*killed) != 0 {
		t.Fatalf("adapter 声明不支持时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandKillSwitchSupportedPathStillExecutes(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "hook:PreToolUse", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{proc(88001001, 1, "codex")})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s), want SUCCEEDED", result.Status, result.Reason)
	}
	if !reflect.DeepEqual(*killed, []int{88001001}) {
		t.Fatalf("killed = %v, want [88001001]", *killed)
	}
	if result.Evidence == nil || result.Evidence.EvidenceType != "process_signal" {
		t.Fatalf("evidence = %+v, want process_signal", result.Evidence)
	}
}

func TestHandleCommandDeclaredCapabilityMustBeSupportedLocally(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "test",
		ExpiresAtUnixNano:  time.Now().Add(time.Hour).UnixNano(),
		RequiredCapability: "os:process:kill",
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "os:process:kill") {
		t.Fatalf("unsupported_reason = %q, want os:process:kill", result.UnsupportedReason)
	}
}

// TestKillManagedProcessesAcceptsNewlyRegisteredProducts 验证 Kilo/Cline/
// OpenClaw/WorkBuddy/DeepSeek 等已注册产品不再因为静态列表缺失而报“未知产品”。
func TestKillManagedProcessesAcceptsNewlyRegisteredProducts(t *testing.T) {
	fakeProcessTable(t, []platform.Process{proc(88002001, 1, "codex")})
	for _, product := range []string{"kilocode", "cline", "openclaw", "workbuddy", "deepseek-harness"} {
		count, err := newTestApp().killManagedProcesses([]string{product})
		if err != nil {
			t.Fatalf("产品 %s 不应被当作未知产品报错：%v", product, err)
		}
		if count != 0 {
			t.Fatalf("产品 %s 没有已验证 matcher 时不应终止进程，count=%d", product, count)
		}
	}
}

func TestKillSessionUnverifiedRegisteredProductIsExplicitlyUnsupported(t *testing.T) {
	fakeProcessTable(t, nil)
	_, err := newTestApp().killSessionProcess("openclaw", "sess-1")
	if !errors.Is(err, errProductProcessControlUnsupported) {
		t.Fatalf("err = %v, want errProductProcessControlUnsupported", err)
	}
	if !strings.Contains(err.Error(), "openclaw") {
		t.Fatalf("err = %v, want product id", err)
	}
}

func TestHandleCommandNonKillSessionTargetIsRejected(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "端点级目标") {
		t.Fatalf("unsupported_reason = %q, want 端点级目标", result.UnsupportedReason)
	}
}

// TestHandleCommandDeclaredCapabilityDoesNotBypassIntrinsicRequirement 验证命令
// 自带的 required_capability（尚未纳入签名）不能替代动作本身需要的平台能力。
func TestHandleCommandDeclaredCapabilityDoesNotBypassIntrinsicRequirement(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateUnsupported)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "test",
		ExpiresAtUnixNano:  time.Now().Add(time.Hour).UnixNano(),
		RequiredCapability: localCapabilityAgentUninstall,
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, platform.CapabilityProcessEnumerate) {
		t.Fatalf("unsupported_reason = %q, want %s", result.UnsupportedReason, platform.CapabilityProcessEnumerate)
	}
	if len(*killed) != 0 {
		t.Fatalf("不得终止进程：killed=%v", *killed)
	}
}

// --- v3 signature and command journal tests ---

func newV3TestCommand(priv ed25519.PrivateKey, params map[string]string) *agentv1.ControlCommand {
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-v3-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_RECOVER,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		Parameters:        stringDetails(params),
		OrganizationId:    "org-test",
		InstallationId:    "inst-1",
		IssuedAtUnixNano:  time.Now().UnixNano(),
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Nonce:             "nonce-v3-1",
		KeyId:             commandPublicKeyID(priv.Public().(ed25519.PublicKey)),
	}
	cmd.ParamsHash = commandParamsHash(cmd.Parameters)
	cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
	return cmd
}

func TestVerifyCommandSignatureV3AcceptsBoundCommand(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := newV3TestCommand(priv, map[string]string{"scope": "test"})
	if err := app.verifyCommandSignature(cmd); err != nil {
		t.Fatalf("verifyCommandSignature: %v", err)
	}
	if err := app.verifyCommandWindow(cmd); err != nil {
		t.Fatalf("verifyCommandWindow: %v", err)
	}
}

func TestVerifyCommandSignatureV3RejectsTamperedField(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cases := []struct {
		name   string
		mutate func(*agentv1.ControlCommand)
	}{
		{"target", func(c *agentv1.ControlCommand) { c.TargetId = "ep-2" }},
		{"organization", func(c *agentv1.ControlCommand) { c.OrganizationId = "org-other" }},
		{"reason", func(c *agentv1.ControlCommand) { c.Reason = "changed" }},
		{"parameters", func(c *agentv1.ControlCommand) { c.Parameters = stringDetails(map[string]string{"scope": "x"}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newV3TestCommand(priv, map[string]string{"scope": "test"})
			tc.mutate(cmd)
			if err := app.verifyCommandSignature(cmd); err == nil {
				t.Fatalf("篡改 %s 后签名校验必须失败", tc.name)
			}
		})
	}
}

func TestVerifyCommandSignatureV3RejectsParamsHashMismatch(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := newV3TestCommand(priv, map[string]string{"scope": "test"})
	// A correctly signed command whose params_hash does not describe its
	// parameters must still be rejected.
	cmd.ParamsHash = strings.Repeat("0", 64)
	cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
	if err := app.verifyCommandSignature(cmd); err == nil || !strings.Contains(err.Error(), "参数哈希") {
		t.Fatalf("err = %v, want 参数哈希不匹配", err)
	}
}

func TestVerifyCommandSignatureV3RejectsUnknownKeyID(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := newV3TestCommand(priv, nil)
	cmd.KeyId = strings.Repeat("f", 64)
	cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
	if err := app.verifyCommandSignature(cmd); err == nil || !strings.Contains(err.Error(), "key_id") {
		t.Fatalf("err = %v, want key_id 不匹配", err)
	}
}

func TestVerifyCommandSignatureV3RejectsOrganizationMismatch(t *testing.T) {
	app, priv := newCommandTestApp(t)
	if err := os.WriteFile(filepath.Join(app.config.IdentityDirPath(), "organization.id"), []byte("org-local"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newV3TestCommand(priv, nil)
	if err := app.verifyCommandSignature(cmd); err == nil || !strings.Contains(err.Error(), "组织") {
		t.Fatalf("err = %v, want 组织不一致", err)
	}
}

func TestVerifyCommandWindowRejectsExpiredAndFutureCommands(t *testing.T) {
	app, priv := newCommandTestApp(t)

	expired := newV3TestCommand(priv, nil)
	expired.IssuedAtUnixNano = time.Now().Add(-2 * time.Hour).UnixNano()
	expired.ExpiresAtUnixNano = time.Now().Add(-time.Hour).UnixNano()
	expired.Signature = ed25519.Sign(priv, commandSignPayloadV3(expired))
	if err := app.verifyCommandWindow(expired); err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("err = %v, want 已过期", err)
	}
	if err := app.verifyCommandSignature(expired); err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("verifyCommandSignature err = %v, want 已过期", err)
	}

	future := newV3TestCommand(priv, nil)
	future.IssuedAtUnixNano = time.Now().Add(10 * time.Minute).UnixNano()
	future.ExpiresAtUnixNano = time.Now().Add(time.Hour).UnixNano()
	future.Signature = ed25519.Sign(priv, commandSignPayloadV3(future))
	if err := app.verifyCommandWindow(future); err == nil || !strings.Contains(err.Error(), "未来") {
		t.Fatalf("err = %v, want 签发时间在未来", err)
	}
}

func TestHandleCommandJournalDeduplicatesReplay(t *testing.T) {
	app, priv := newCommandTestApp(t)
	app.scanNow = make(chan struct{}, 4)
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-dup-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		RequiredCapability: "agent:scan",
		Nonce:              "nonce-dup-1",
	}
	signCommandForTest(t, priv, cmd)

	first := app.handleCommand(cmd)
	if first.Status != agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED {
		t.Fatalf("first status = %v (%s)", first.Status, first.Reason)
	}
	if len(app.scanNow) != 1 {
		t.Fatalf("首次执行应触发一次扫描，queued=%d", len(app.scanNow))
	}
	second := app.handleCommand(cmd)
	if second.Status != first.Status || second.Reason != first.Reason || second.CompletedAtUnixNano != first.CompletedAtUnixNano {
		t.Fatalf("重复命令必须返回历史结果：first=%+v second=%+v", first, second)
	}
	if len(app.scanNow) != 1 {
		t.Fatalf("重复命令不得再次执行副作用，queued=%d", len(app.scanNow))
	}
	journal, err := app.commandJournal()
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := journal.lookup(cmd.CommandId, cmd.Nonce); err != nil || !found {
		t.Fatalf("journal lookup found=%v err=%v", found, err)
	}
}

func TestHandleCommandRejectsCorruptJournalAndDoesNotExecute(t *testing.T) {
	app, priv := newCommandTestApp(t)
	app.scanNow = make(chan struct{}, 4)
	if err := os.WriteFile(filepath.Join(app.config.IdentityDirPath(), commandJournalFileName), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-corrupt-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		RequiredCapability: "agent:scan",
		Nonce:              "nonce-corrupt-1",
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v, want FAILED", result.Status)
	}
	if !strings.Contains(result.Reason, "日志") {
		t.Fatalf("reason = %q, want 明确说明日志损坏", result.Reason)
	}
	if len(app.scanNow) != 0 {
		t.Fatalf("日志损坏时必须拒绝执行，queued=%d", len(app.scanNow))
	}
}

func TestHandleCommandRecordsFailedAndUnsupportedResults(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := &agentv1.ControlCommand{
		CommandId:  "cmd-unsupported-1",
		Action:     agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:   "sess-1",
		Reason:     "scan",
		Nonce:      "nonce-unsupported-1",
	}
	signCommandForTest(t, priv, cmd)

	first := app.handleCommand(cmd)
	if first.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("first status = %v (%s)", first.Status, first.Reason)
	}
	journal, err := app.commandJournal()
	if err != nil {
		t.Fatal(err)
	}
	recorded, found, err := journal.lookup(cmd.CommandId, cmd.Nonce)
	if err != nil || !found {
		t.Fatalf("unsupported 结果必须写入日志：found=%v err=%v", found, err)
	}
	if recorded.Status != first.Status {
		t.Fatalf("recorded status = %v, want %v", recorded.Status, first.Status)
	}
	second := app.handleCommand(cmd)
	if second.Status != first.Status || second.Reason != first.Reason {
		t.Fatalf("重复命令必须返回历史 unsupported 结果：%+v", second)
	}
}

func TestCommandSignPayloadV3Golden(t *testing.T) {
	params := stringDetails(map[string]string{"b": "2", "a": "1"})
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		ExpiresAtUnixNano:  2000,
		Parameters:         params,
		OrganizationId:     "org-1",
		InstallationId:     "inst-1",
		Product:            "claude-code",
		IssuedAtUnixNano:   1000,
		Nonce:              "nonce-1",
		ApprovalId:         "grant-1",
		ParamsHash:         commandParamsHash(params),
		RequiredCapability: "agent:scan",
		KeyId:              "key-1",
	}
	want := "axivow-command-v3\norg-1\ninst-1\ncmd-1\n4\n1\nep-1\nclaude-code\n1000\n2000\nnonce-1\ngrant-1\n" +
		cmd.ParamsHash + "\nagent:scan\nkey-1\nscan\n{\"a\":\"1\",\"b\":\"2\"}"
	if got := string(commandSignPayloadV3(cmd)); got != want {
		t.Fatalf("v3 payload = %q\nwant %q", got, want)
	}
}

// --- P2.4 kill session / kill agent semantics ---

func TestHandleCommandKillSessionReportsPartial(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	goodHome := t.TempDir()
	expiredHome := t.TempDir()
	fakeSessionHomes(t, goodHome, expiredHome)
	recordClientSessionPID(t, goodHome, "native-partial", agentruntime.ProductCodex, 66001)
	writeRawSessionRecord(t, expiredHome, "native-partial", map[string]any{
		"session_id":  "native-partial",
		"product":     agentruntime.ProductCodex,
		"pid":         66002,
		"pid_kind":    agentruntime.PIDKindClient,
		"observed_at": time.Now().Add(-2 * agentruntime.SessionPIDMaxAge).UTC(),
	})
	killed := fakeProcessTable(t, []platform.Process{
		proc(66001, 1, "codex"),
		proc(66002, 1, "codex"),
	})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-session-partial",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "native-partial",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL {
		t.Fatalf("status = %v (%s), want PARTIAL", result.Status, result.Reason)
	}
	if !result.Partial {
		t.Fatal("partial 结果必须设置 partial=true")
	}
	if !reflect.DeepEqual(*killed, []int{66001}) {
		t.Fatalf("killed = %v, want [66001]", *killed)
	}
	if result.Evidence == nil || result.Evidence.SubjectType != "session" || result.Evidence.SubjectId != "native-partial" {
		t.Fatalf("evidence = %+v, want session/native-partial", result.Evidence)
	}
	if got := result.Evidence.Details.GetFields()["session_id"].GetStringValue(); got != "native-partial" {
		t.Fatalf("session_id evidence = %q", got)
	}
}

func TestHandleCommandKillSessionNoProcessFails(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	fakeSessionHomes(t, t.TempDir())
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-session-none",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "missing-session",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v (%s), want FAILED", result.Status, result.Reason)
	}
	if len(*killed) != 0 {
		t.Fatalf("未匹配到会话时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandKillAgentForeignTargetFails(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{proc(77001, 1, "codex")})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-foreign",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "another-installation",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v (%s), want FAILED", result.Status, result.Reason)
	}
	if len(*killed) != 0 {
		t.Fatalf("非本机 Agent 目标不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandKillAgentTargetsManagedProcesses(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{
		proc(77002, 1, "codex"),
		proc(77003, 1, "vim"),
	})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-own",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "inst-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s), want SUCCEEDED", result.Status, result.Reason)
	}
	if !reflect.DeepEqual(*killed, []int{77002}) {
		t.Fatalf("killed = %v, want [77002]", *killed)
	}
	if result.Evidence == nil || result.Evidence.SubjectType != "agent" || result.Evidence.SubjectId != "inst-1" {
		t.Fatalf("evidence = %+v, want agent/inst-1", result.Evidence)
	}
}

func TestHandleCommandKillAgentWithoutMatcherIsUnsupported(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{proc(77004, 1, "openclaw")})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-openclaw",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "inst-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "openclaw"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "openclaw") {
		t.Fatalf("unsupported_reason = %q, want product id", result.UnsupportedReason)
	}
	if len(*killed) != 0 {
		t.Fatalf("无 matcher 时不得终止进程：killed=%v", *killed)
	}
}
