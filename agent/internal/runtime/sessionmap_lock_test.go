package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// Process-table enumeration can be slow (notably macOS ps/Windows snapshot).
// Resolve must release the per-session lock while enumerating so a hook process
// can still record its own PID; the final write merges the newer hook PID.
func TestResolveEnumerationDoesNotBlockHookPIDWrite(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	const sessionID = "sess-enum-lock"
	const firstHook, secondHook, clientPID = 4210, 4220, 4180
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	restore := SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return []platform.Process{
			testProc(firstHook, 4190, "axivow-agent"),
			testProc(secondHook, 4190, "axivow-agent"),
			testProc(4190, clientPID, "sh"),
			testProc(clientPID, 1, "codex"),
		}, nil
	})
	defer restore()

	if err := RecordHookSessionPID(spool, sessionID, ProductCodex, firstHook); err != nil {
		t.Fatal(err)
	}
	resolveDone := make(chan error, 1)
	go func() {
		resolveDone <- ResolveSessionClientPIDContextFrom(context.Background(), spool, sessionID, ProductCodex, firstHook)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("resolution did not start enumeration")
	}

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- RecordHookSessionPID(spool, sessionID, ProductCodex, secondHook)
	}()
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("RecordHookSessionPID: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hook PID write blocked while resolution enumerated")
	}

	close(release)
	released = true
	if err := <-resolveDone; err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	rec, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != secondHook || rec.ClientPID != clientPID || rec.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("final record = %+v", rec)
	}
}
