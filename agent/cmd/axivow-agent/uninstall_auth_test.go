package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestMachineUninstallPrivilegeGate(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".axivow", "events.jsonl")
	if err := authorizeMachinePurge(true, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("authorized request left denial evidence: %v", err)
	}
	if err := authorizeMachinePurge(false, home); err == nil || !strings.Contains(err.Error(), "管理员") {
		t.Fatalf("expected denial, got %v", err)
	}
	batch, err := runtime.ReadEventBatch(path, runtime.EventCursor{}, 64<<10)
	if err != nil || batch == nil {
		t.Fatalf("could not replay offline denial: %v", err)
	}
	if len(batch.Records) != 1 || batch.Records[0].NativeEventName != "AxivowLocalUninstallDenied" || batch.Records[0].Fields["reason"] != "os_admin_required" {
		t.Fatalf("unexpected spool records: %+v", batch.Records)
	}
}
