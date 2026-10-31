package cursor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// stubProductPIDChain injects a synthetic process chain: the hook process is a
// direct child of a process with parentExecutable. No real process is inspected.
func stubProductPIDChain(t *testing.T, parentExecutable string) {
	t.Helper()
	original := productPIDEnumerator
	productPIDEnumerator = func() func(context.Context) ([]platform.Process, error) {
		return func(context.Context) ([]platform.Process, error) {
			return []platform.Process{
				{PID: os.Getpid(), PPID: 4242, Executable: "/opt/axivow/axivow-agent"},
				{PID: 4242, PPID: 1, Executable: parentExecutable},
			}, nil
		}
	}
	t.Cleanup(func() { productPIDEnumerator = original })
}

func TestHookRecordsResolvedProductPID(t *testing.T) {
	stubProductPIDChain(t, "/Applications/Cursor.app/Contents/MacOS/Cursor")
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := hookPayload(t, eventPreToolUse, map[string]any{
		"tool_name":   "Shell",
		"tool_use_id": "toolu-pid",
		"tool_input":  map[string]any{"command": "ls"},
	})
	if _, err := runCursorHook(t, runtime.DefaultObservePolicy(), input, spoolPath); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	rec, err := runtime.LoadSessionPID(filepath.Dir(spoolPath), "conv-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4242 || rec.Product != productID {
		t.Fatalf("record = %+v，期望解析后的 PID 4242 / product %q", rec, productID)
	}
}

func TestHookSkipsSessionPIDWhenUnresolved(t *testing.T) {
	stubProductPIDChain(t, "/usr/bin/python3")
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := hookPayload(t, eventPreToolUse, map[string]any{
		"tool_name":   "Shell",
		"tool_use_id": "toolu-pid-unresolved",
		"tool_input":  map[string]any{"command": "ls"},
	})
	if _, err := runCursorHook(t, runtime.DefaultObservePolicy(), input, spoolPath); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if _, err := runtime.LoadSessionPID(filepath.Dir(spoolPath), "conv-1"); err == nil {
		t.Fatal("未解析到产品进程时不得记录 Hook 自身 PID")
	}
}
