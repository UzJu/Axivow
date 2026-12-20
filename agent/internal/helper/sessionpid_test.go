package helper

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func codexHelperPayload(t *testing.T, sessionID string) []byte {
	t.Helper()
	return []byte(fmt.Sprintf(`{"hook_event_name":"PreToolUse","session_id":%q,"turn_id":"turn-1","permission_mode":"default","tool_name":"Bash","tool_use_id":"call-1","tool_input":{"command":"echo ok"}}`, sessionID))
}

func startCodexHelper(t *testing.T) (*Server, string, string) {
	t.Helper()
	ad, ok := integration.DefaultAdapters().Get("codex")
	if !ok {
		t.Fatal("未注册 codex adapter")
	}
	srv, statePath := startTestHelper(t, Options{Adapter: ad})
	spool := filepath.Join(filepath.Dir(statePath), "events.jsonl")
	return srv, statePath, spool
}

func waitNoResolving(t *testing.T, key string) {
	t.Helper()
	waitForCondition(t, 2*time.Second, func() bool {
		_, loading := resolvingSessions.Load(key)
		return !loading
	})
}

func codexProcessTable(hookPIDs []int, midPID, clientPID int) []platform.Process {
	procs := make([]platform.Process, 0, len(hookPIDs)+2)
	for _, pid := range hookPIDs {
		procs = append(procs, platform.Process{
			PID: pid, PPID: midPID, Name: "axivow-agent", Executable: "/usr/local/bin/axivow-agent",
		})
	}
	procs = append(procs,
		platform.Process{PID: midPID, PPID: clientPID, Name: "sh", Executable: "/bin/sh"},
		platform.Process{PID: clientPID, PPID: 1, Name: "codex", Executable: "/usr/local/bin/codex"},
	)
	return procs
}

// 同一会话 20 次串行 Codex PreToolUse：响应前不枚举，首次解析后复用缓存，
// 总计只枚举一次，最终客户端 PID 正确。
func TestCodexSerialHookEventsEnumerateOnce(t *testing.T) {
	const sessionID = "codex-serial-20"
	const midPID, clientPID = 810000, 820000
	_, statePath, spool := startCodexHelper(t)
	hookPIDs := make([]int, 20)
	for i := range hookPIDs {
		hookPIDs[i] = 800000 + i
	}
	var calls int32
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		return codexProcessTable(hookPIDs, midPID, clientPID), nil
	})
	defer restoreEnum()

	key := "codex|" + sessionID
	for i, hookPID := range hookPIDs {
		if err := runtime.RecordHookSessionPID(spool, sessionID, "codex", hookPID); err != nil {
			t.Fatal(err)
		}
		if _, err := Evaluate(statePath, "codex", codexHelperPayload(t, sessionID), 3*time.Second); err != nil {
			t.Fatalf("第 %d 次 Evaluate: %v", i+1, err)
		}
		waitNoResolving(t, key)
		if got := atomic.LoadInt32(&calls); got > 1 {
			t.Fatalf("第 %d 次事件后累计枚举 %d 次，期望最多 1 次", i+1, got)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("20 次串行事件总枚举 %d 次，期望 1 次", got)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient || rec.ClientPID != clientPID {
		t.Fatalf("最终 client PID 异常: %+v", rec)
	}
	if rec.HookPID != hookPIDs[len(hookPIDs)-1] {
		t.Fatalf("最新 hook PID = %d，期望 %d", rec.HookPID, hookPIDs[len(hookPIDs)-1])
	}
}

// 后台解析枚举阻塞时，hook 响应仍应立即返回，证明响应前没有任何同步枚举。
func TestCodexHookResponseDoesNotWaitForBackgroundResolution(t *testing.T) {
	const sessionID = "codex-async"
	const hookPID, midPID, clientPID = 830000, 830001, 830002
	_, statePath, spool := startCodexHelper(t)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return codexProcessTable([]int{hookPID}, midPID, clientPID), nil
	})
	defer restoreEnum()
	defer close(release)
	if err := runtime.RecordHookSessionPID(spool, sessionID, "codex", hookPID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Evaluate(statePath, "codex", codexHelperPayload(t, sessionID), 3*time.Second)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("后台 PID 解析未启动")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("后台解析未完成时 hook 响应被阻塞（响应前仍在枚举）")
	}
	release <- struct{}{}
	waitNoResolving(t, "codex|"+sessionID)
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient {
		t.Fatalf("后台解析结果异常: %+v", rec)
	}
}

// 并发事件 single-flight 合并为一次枚举。
func TestCodexConcurrentHookEventsSingleFlight(t *testing.T) {
	const sessionID = "codex-concurrent"
	const midPID, clientPID = 840000, 840001
	const n = 20
	_, statePath, spool := startCodexHelper(t)
	hookPIDs := make([]int, n)
	for i := range hookPIDs {
		hookPIDs[i] = 850000 + i
	}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var calls int32
	restoreEnum := runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return codexProcessTable(hookPIDs, midPID, clientPID), nil
	})
	defer restoreEnum()
	defer close(release)

	type result struct {
		idx int
		err error
	}
	results := make(chan result, n)
	for i, hookPID := range hookPIDs {
		go func(i, hookPID int) {
			if err := runtime.RecordHookSessionPID(spool, sessionID, "codex", hookPID); err != nil {
				results <- result{i, err}
				return
			}
			_, err := Evaluate(statePath, "codex", codexHelperPayload(t, sessionID), 3*time.Second)
			results <- result{i, err}
		}(i, hookPID)
	}
	for i := 0; i < n; i++ {
		select {
		case r := <-results:
			if r.err != nil {
				t.Fatalf("并发事件 %d: %v", r.idx, r.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("并发 hook 响应被后台枚举阻塞")
		}
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("后台解析未启动")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("并发事件枚举 %d 次，期望 single-flight 合并为 1 次", got)
	}
	release <- struct{}{}
	waitNoResolving(t, "codex|"+sessionID)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("释放后总枚举 %d 次，期望 1 次", got)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient || rec.ClientPID != clientPID {
		t.Fatalf("并发解析最终记录异常: %+v", rec)
	}
}
