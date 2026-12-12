package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadRunnerStatus(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "runner.sock")
	now := time.Now().UTC()
	if status := ReadRunnerStatus(socket, now); status.State != "unavailable" || !status.LastHeartbeat.IsZero() {
		t.Fatalf("missing record must be unavailable: %+v", status)
	}
	status := UnavailableRunnerStatus()
	status.State, status.MaxSandboxes, status.ActiveSandboxes = "ready", 2, 1
	status.LastHeartbeat = now
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	path := RunnerStatusPath(socket)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	if got := ReadRunnerStatus(socket, now); got.State != "ready" || got.MaxSandboxes != 2 || got.ActiveSandboxes != 1 {
		t.Fatalf("fresh record must show live status and capacity: %+v", got)
	}
	if got := ReadRunnerStatus(socket, now.Add(time.Minute)); got.State != "unavailable" || !got.LastHeartbeat.Equal(now) || got.MaxSandboxes != 0 {
		t.Fatalf("stale record must not advertise live capacity: %+v", got)
	}
}
