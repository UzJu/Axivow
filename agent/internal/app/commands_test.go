package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// newKillTestApp points discovery at one synthetic home so session records can
// be loaded without touching real user state.
func newKillTestApp(t *testing.T) (*App, string) {
	t.Helper()
	parent := t.TempDir()
	home := filepath.Join(parent, "alice")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	a := &App{
		logger: slog.Default(),
		config: config.Config{Discovery: config.DiscoveryConfig{
			UserHomesGlob: filepath.Join(parent, "*"),
		}},
	}
	return a, home
}

func recordTestSessionPID(t *testing.T, home, sessionID, product string, pid int) {
	t.Helper()
	if err := agentruntime.RecordSessionPID(filepath.Join(home, ".axivow", "events.jsonl"), sessionID, product, pid); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
}

// recordLegacySessionPID writes a pre-product record the way older adapters did.
func recordLegacySessionPID(t *testing.T, home, sessionID string, pid int) {
	t.Helper()
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, sessionID, "claude-code", pid); err != nil {
		t.Fatal(err)
	}
	// 复用 runtime 的文件命名规则，再删除产品字段以模拟历史记录。
	dir := filepath.Join(home, ".axivow", "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var path string
	for _, entry := range entries {
		if !entry.IsDir() {
			path = filepath.Join(dir, entry.Name())
		}
	}
	if path == "" {
		t.Fatal("未找到会话记录文件")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	delete(record, "product")
	legacy, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProcessMatcherFor(t *testing.T) {
	cases := []struct {
		name    string
		product string
		proc    platform.Process
		want    bool
	}{
		{"claude executable", "claude-code", platform.Process{Executable: "/usr/local/bin/claude"}, true},
		{"claude name fallback", "claude-code", platform.Process{Name: "claude.exe"}, true},
		{"codex", "codex", platform.Process{Executable: "/usr/local/bin/codex"}, true},
		{"cursor app", "cursor", platform.Process{Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"}, true},
		{"cursor helper", "cursor", platform.Process{Name: "Cursor Helper (Renderer)"}, true},
		{"cursor agent", "cursor", platform.Process{Executable: "/usr/local/bin/cursor-agent"}, true},
		{"cursor lowercase exact", "cursor", platform.Process{Executable: "/usr/bin/cursor"}, true},
		{"xcursorgen", "cursor", platform.Process{Executable: "/usr/bin/xcursorgen"}, false},
		{"cursor not claude", "cursor", platform.Process{Executable: "/usr/local/bin/claude"}, false},
		{"claude not codex", "claude-code", platform.Process{Executable: "/usr/local/bin/codex"}, false},
		{"agent itself", "claude-code", platform.Process{Executable: "/opt/axivow/axivow-agent"}, false},
		{"unrelated", "codex", platform.Process{Executable: "/usr/bin/python3"}, false},
		{"empty process", "cursor", platform.Process{}, false},
	}
	for _, c := range cases {
		match := ProcessMatcherFor(c.product)
		if match == nil {
			t.Fatalf("%s: matcher for %q is nil", c.name, c.product)
		}
		if got := match(c.proc); got != c.want {
			t.Fatalf("%s: match=%v, want %v", c.name, got, c.want)
		}
	}
	if ProcessMatcherFor("hermes") != nil {
		t.Fatal("未知产品不得返回默认匹配器")
	}
	if ProcessMatcherFor("") != nil {
		t.Fatal("空产品不得返回默认匹配器")
	}
}

func TestKillSessionProcessKillsRecordedCursorProcess(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "cursor-session-1"
	recordTestSessionPID(t, home, sessionID, "cursor", 7777)

	procs := []platform.Process{
		{PID: 7777, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
		{PID: 8888, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
	}
	var killed []int
	count, err := a.killSessionFromProcs("", sessionID, procs, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("killSessionFromProcs: %v", err)
	}
	if count != 1 || len(killed) != 1 || killed[0] != 7777 {
		t.Fatalf("killed = %v, count = %d；期望只终止记录中的 PID 7777", killed, count)
	}
}

func TestKillSessionProcessDoesNotKillReusedPIDForOtherProcess(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "cursor-session-2"
	recordTestSessionPID(t, home, sessionID, "cursor", 7777)

	// 记录中的 PID 已被无关进程复用；另一个 Cursor 进程不属于该会话。
	procs := []platform.Process{
		{PID: 7777, Executable: "/usr/bin/python3"},
		{PID: 9999, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
	}
	var killed []int
	count, err := a.killSessionFromProcs("", sessionID, procs, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("killSessionFromProcs: %v", err)
	}
	if count != 0 || len(killed) != 0 {
		t.Fatalf("killed = %v；不得误杀同名无关进程", killed)
	}
}

func TestKillSessionProcessRejectsProductMismatch(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "cursor-session-3"
	recordTestSessionPID(t, home, sessionID, "cursor", 7777)

	// 记录是 cursor，但 PID 已被 claude 进程复用；命令却声明 claude-code。
	// 产品不一致必须跳过并明确报告，绝不能因为载荷指向 claude 就终止。
	procs := []platform.Process{
		{PID: 7777, Executable: "/usr/local/bin/claude"},
	}
	var killed []int
	count, err := a.killSessionFromProcs("claude-code", sessionID, procs, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if !errors.Is(err, errSessionProductMismatch) {
		t.Fatalf("期望产品不一致错误，得到 %v", err)
	}
	if count != 0 || len(killed) != 0 {
		t.Fatalf("killed = %v；产品不一致时不得终止", killed)
	}
	if !strings.Contains(err.Error(), "cursor") || !strings.Contains(err.Error(), "claude-code") {
		t.Fatalf("错误应明确报告双方产品: %v", err)
	}
}

func TestKillSessionProcessAcceptsMatchingProduct(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "cursor-session-5"
	recordTestSessionPID(t, home, sessionID, "cursor", 7777)

	procs := []platform.Process{
		{PID: 7777, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
	}
	var killed []int
	count, err := a.killSessionFromProcs("cursor", sessionID, procs, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("killSessionFromProcs: %v", err)
	}
	if count != 1 || len(killed) != 1 || killed[0] != 7777 {
		t.Fatalf("killed = %v, count = %d；产品一致时应终止记录 PID", killed, count)
	}
}

func TestKillSessionProcessUnknownRecordedProduct(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "unknown-product-session"
	recordTestSessionPID(t, home, sessionID, "hermes", 7777)

	procs := []platform.Process{{PID: 7777, Executable: "/usr/local/bin/hermes"}}
	called := false
	_, err := a.killSessionFromProcs("", sessionID, procs, func(int) error {
		called = true
		return nil
	})
	if !errors.Is(err, errUnknownKillProduct) {
		t.Fatalf("未知记录产品应明确报错，得到 %v", err)
	}
	if called {
		t.Fatal("未知记录产品不得终止进程")
	}
}

func TestKillSessionProcessLegacyRecordUsesClaudeCode(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "legacy-session-1"
	recordLegacySessionPID(t, home, sessionID, 7777)

	procs := []platform.Process{
		{PID: 7777, Executable: "/usr/local/bin/claude"},
	}
	var killed []int
	count, err := a.killSessionFromProcs("", sessionID, procs, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("killSessionFromProcs: %v", err)
	}
	if count != 1 || len(killed) != 1 || killed[0] != 7777 {
		t.Fatalf("killed = %v, count = %d；历史记录应按 claude-code 终止", killed, count)
	}
}

func TestKillSessionProcessUnknownProduct(t *testing.T) {
	a, home := newKillTestApp(t)
	const sessionID = "cursor-session-4"
	recordTestSessionPID(t, home, sessionID, "claude-code", 7777)

	procs := []platform.Process{
		{PID: 7777, Executable: "/usr/local/bin/claude"},
	}
	called := false
	_, err := a.killSessionFromProcs("hermes", sessionID, procs, func(int) error {
		called = true
		return nil
	})
	if err == nil {
		t.Fatal("未知产品应返回明确错误")
	}
	if !strings.Contains(err.Error(), "hermes") {
		t.Fatalf("错误应指出未知产品: %v", err)
	}
	if called {
		t.Fatal("未知产品不得终止任何进程")
	}
}

func TestKillManagedProcessesCoversBuiltinProducts(t *testing.T) {
	a, _ := newKillTestApp(t)
	var killed []int
	procs := []platform.Process{
		{PID: 1, Executable: "/sbin/launchd"},
		{PID: 11, Executable: "/usr/local/bin/claude"},
		{PID: 12, Executable: "/usr/local/bin/codex"},
		{PID: 13, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
		{PID: 14, Executable: "/usr/local/bin/cursor-agent"},
		{PID: 15, Name: "Cursor Helper (Renderer)"},
		{PID: 16, Executable: "/usr/bin/python3"},
		{PID: os.Getpid(), Executable: "/usr/local/bin/claude"},
	}
	count, err := a.killProcessesForProducts(procs, mustMatchers(t, nil), func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("killProcessesForProducts: %v", err)
	}
	want := []int{11, 12, 13, 14, 15}
	if count != len(want) {
		t.Fatalf("count = %d, want %d (killed=%v)", count, len(want), killed)
	}
	for i, pid := range want {
		if killed[i] != pid {
			t.Fatalf("killed = %v, want %v", killed, want)
		}
	}
}

func TestKillManagedProcessesWithUnknownProductSkipsEnumeration(t *testing.T) {
	a, _ := newKillTestApp(t)
	enumerated := false
	terminated := false
	_, err := a.killManagedProcessesWith([]string{"claude-code", "hermes"},
		func(context.Context) ([]platform.Process, error) {
			enumerated = true
			return []platform.Process{{PID: 11, Executable: "/usr/local/bin/claude"}}, nil
		},
		func(int) error {
			terminated = true
			return nil
		})
	if !errors.Is(err, errUnknownKillProduct) {
		t.Fatalf("未知产品应返回明确错误，得到 %v", err)
	}
	if enumerated {
		t.Fatal("未知产品必须在校验阶段失败，不得枚举进程")
	}
	if terminated {
		t.Fatal("校验失败时不得终止任何进程")
	}
}

func TestKillManagedProcessesWithCoversBuiltinProducts(t *testing.T) {
	a, _ := newKillTestApp(t)
	procs := []platform.Process{
		{PID: 11, Executable: "/usr/local/bin/claude"},
		{PID: 12, Executable: "/usr/local/bin/codex"},
		{PID: 13, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
		{PID: 16, Executable: "/usr/bin/python3"},
	}
	var killed []int
	count, err := a.killManagedProcessesWith(nil,
		func(context.Context) ([]platform.Process, error) { return procs, nil },
		func(pid int) error {
			killed = append(killed, pid)
			return nil
		})
	if err != nil {
		t.Fatalf("killManagedProcessesWith: %v", err)
	}
	if count != 3 || len(killed) != 3 {
		t.Fatalf("killed = %v, count = %d；端点级应覆盖三个内置产品", killed, count)
	}
}

func TestKillManagedProcessesSingleProduct(t *testing.T) {
	a, _ := newKillTestApp(t)
	var killed []int
	procs := []platform.Process{
		{PID: 11, Executable: "/usr/local/bin/claude"},
		{PID: 13, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
	}
	count, err := a.killProcessesForProducts(procs, mustMatchers(t, []string{"cursor"}), func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("killProcessesForProducts: %v", err)
	}
	if count != 1 || len(killed) != 1 || killed[0] != 13 {
		t.Fatalf("killed = %v, count = %d；显式产品只应终止该产品", killed, count)
	}
}

func mustMatchers(t *testing.T, products []string) []func(platform.Process) bool {
	t.Helper()
	matchers, err := matchersForProducts(products)
	if err != nil {
		t.Fatalf("matchersForProducts: %v", err)
	}
	return matchers
}

// TestIntegrationStateDirFollowsPolicyCache：远端卸载必须与 CLI 使用同一状态
// 目录；配置了 policy_cache_file 时取它所在目录，否则退回 home/.axivow。
func TestIntegrationStateDirFollowsPolicyCache(t *testing.T) {
	a := &App{}
	if got := a.integrationStateDir("/home/alice"); got != filepath.Join("/home/alice", ".axivow") {
		t.Fatalf("无配置时状态目录 = %q", got)
	}
	a.config = config.Config{State: config.StateConfig{
		PolicyCacheFile: "/var/lib/axivow/agent-policy-cache.json",
	}}
	if got := a.integrationStateDir("/home/alice"); got != "/var/lib/axivow" {
		t.Fatalf("配置 policy_cache_file 时状态目录 = %q，期望 /var/lib/axivow", got)
	}
}
