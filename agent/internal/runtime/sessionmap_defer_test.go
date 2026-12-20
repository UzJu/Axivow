package runtime

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// Helper-run adapter handlers must not overwrite the hook PID written by the
// hook process or walk the process table synchronously; local fallback (not
// deferred) keeps the existing behaviour.
func TestDeferredAdapterPIDSuppressesHookWrites(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	const sessionID = "defer-session"
	const hookPID, clientPID = 410001, 410002

	if err := RecordHookSessionPID(spool, sessionID, "cursor", hookPID); err != nil {
		t.Fatal(err)
	}
	var calls int32
	restoreEnum := SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		atomic.AddInt32(&calls, 1)
		return []platform.Process{
			{PID: hookPID, PPID: clientPID, Name: "axivow-agent", Executable: "/bin/axivow-agent"},
			{PID: clientPID, PPID: 1, Name: "cursor", Executable: "/bin/cursor"},
		}, nil
	})
	defer restoreEnum()

	restore := DeferAdapterSessionPIDResolution()
	defer restore()
	if err := RecordSessionPID(spool, sessionID, "cursor", 999999, PIDKindHook); err != nil {
		t.Fatal(err)
	}
	if err := RecordHookSessionPID(spool, sessionID, "cursor", 999999); err != nil {
		t.Fatal(err)
	}
	restore()

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("deferred hook writes enumerated %d times, want 0", got)
	}
	rec, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != hookPID || rec.HookProcessPID() != hookPID {
		t.Fatalf("deferred write overwrote hook PID: %+v", rec)
	}

	// Outside helper context the adapter helper and synchronous resolution still work.
	if err := RecordAdapterSessionPID(spool, sessionID, "cursor", hookPID); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("non-deferred adapter resolution enumerated %d times, want 1", got)
	}
	resolved, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.PID != clientPID || resolved.ClientPID != clientPID || resolved.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("resolved record = %+v", resolved)
	}
}
