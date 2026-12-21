package runtime

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// Adapter handlers must not overwrite the hook PID written by the hook process
// or walk the process table synchronously when running inside the helper
// process. The role is a process-level flag, not a per-request counter, so
// overlapping requests cannot interfere with each other. Local fallback (hook
// process) keeps the adapter APIs active.
func TestAdapterPIDAPIsRespectHelperProcessRole(t *testing.T) {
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

	restoreMode := SetAdapterHelperProcessForTest(true)
	if err := RecordAdapterSessionPID(spool, sessionID, "cursor", 999999); err != nil {
		t.Fatal(err)
	}
	if err := RecordAdapterHookSessionPID(spool, sessionID, "cursor", 999999); err != nil {
		t.Fatal(err)
	}
	// Core hook-process recording remains available for the hook pre-record
	// (and tests simulating it) even while helper mode is active.
	if err := RecordHookSessionPID(spool, sessionID, "cursor", hookPID+1); err != nil {
		t.Fatal(err)
	}
	restoreMode()

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("helper adapter hook writes enumerated %d times, want 0", got)
	}
	rec, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookPID != hookPID+1 || rec.HookProcessPID() != hookPID+1 {
		t.Fatalf("helper adapter writes overwrote hook PID: %+v", rec)
	}

	// Outside helper context the adapter helper and synchronous resolution still work.
	if err := RecordAdapterSessionPID(spool, sessionID, "cursor", hookPID); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("non-helper adapter resolution enumerated %d times, want 1", got)
	}
	resolved, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.PID != clientPID || resolved.ClientPID != clientPID || resolved.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("resolved record = %+v", resolved)
	}
}
