package codex

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func codexPreToolUseInput(t *testing.T, sessionID string) string {
	t.Helper()
	return jsonInput(t, map[string]any{
		"hook_event_name": "PreToolUse",
		"session_id":      sessionID,
		"turn_id":         fixtureTurnID,
		"tool_name":       "Bash",
		"tool_use_id":     fixtureToolID,
		"tool_input":      map[string]any{"command": "echo ok"},
	})
}

func fakeCodexProcesses(calls *int, procs []platform.Process) func() {
	*calls = 0
	return runtime.SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		*calls++
		return procs, nil
	})
}

func TestHandleHookInsideHelperSkipsPIDRecordAndEnumeration(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	hookPID := os.Getpid() + 4242
	if err := runtime.RecordHookSessionPID(spool, "sess-helper", productID, hookPID); err != nil {
		t.Fatal(err)
	}
	calls := 0
	restoreEnum := fakeCodexProcesses(&calls, []platform.Process{
		{PID: hookPID, PPID: 1, Name: "codex", Executable: "/usr/local/bin/codex"},
	})
	defer restoreEnum()

	restoreScope := runtime.DeferAdapterSessionPIDResolution()
	defer restoreScope()
	var out bytes.Buffer
	err := HandleHook(strings.NewReader(codexPreToolUseInput(t, "sess-helper")), &out,
		runtime.DefaultObservePolicy(), spool, "codex-inst")
	restoreScope()
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if calls != 0 {
		t.Fatalf("helper 内 adapter 不得同步枚举进程表，实际 %d 次", calls)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), "sess-helper")
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != hookPID || rec.PID != hookPID || rec.EffectivePIDKind() != runtime.PIDKindHook {
		t.Fatalf("helper 不应覆盖真实 hook PID: %+v", rec)
	}
	if rec.PID == os.Getpid() {
		t.Fatalf("不得把 helper 自身 PID 记录为 hook: %+v", rec)
	}
}

func TestHandleHookLocalFallbackResolvesClient(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	hookPID := os.Getpid()
	const midPID, clientPID = 930001, 930002
	if err := runtime.RecordHookSessionPID(spool, "sess-fallback", productID, hookPID); err != nil {
		t.Fatal(err)
	}
	calls := 0
	restoreEnum := fakeCodexProcesses(&calls, []platform.Process{
		{PID: hookPID, PPID: midPID, Name: "axivow-agent", Executable: "/usr/local/bin/axivow-agent"},
		{PID: midPID, PPID: clientPID, Name: "sh", Executable: "/bin/sh"},
		{PID: clientPID, PPID: 1, Name: "codex", Executable: "/usr/local/bin/codex"},
	})
	defer restoreEnum()

	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(codexPreToolUseInput(t, "sess-fallback")), &out,
		runtime.DefaultObservePolicy(), spool, "codex-inst"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if calls != 1 {
		t.Fatalf("本地 fallback 应解析一次客户端，实际 %d 次", calls)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spool), "sess-fallback")
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != clientPID || rec.EffectivePIDKind() != runtime.PIDKindClient ||
		rec.ClientPID != clientPID || rec.HookPID != hookPID {
		t.Fatalf("本地 fallback 客户端解析异常: %+v", rec)
	}
}
