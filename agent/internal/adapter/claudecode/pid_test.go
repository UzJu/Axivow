package claudecode

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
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
	stubProductPIDChain(t, "/usr/local/bin/claude")
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	input := `{"hook_event_name":"PreToolUse","session_id":"sess-resolved","tool_name":"Bash","tool_input":{"command":"ls"}}`
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	rec, err := runtime.LoadSessionPID(dir, "sess-resolved")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4242 || rec.Product != productID {
		t.Fatalf("record = %+v，期望解析后的 PID 4242 / product %q", rec, productID)
	}
}

func TestHookSkipsSessionPIDWhenUnresolved(t *testing.T) {
	stubProductPIDChain(t, "/usr/bin/python3")
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	input := `{"hook_event_name":"PreToolUse","session_id":"sess-unresolved","tool_name":"Bash","tool_input":{"command":"ls"}}`
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if _, err := runtime.LoadSessionPID(dir, "sess-unresolved"); err == nil {
		t.Fatal("未解析到产品进程时不得记录 Hook 自身 PID")
	}
}
