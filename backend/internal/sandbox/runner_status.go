package sandbox

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

const runnerStatusKind = "skill_runner"

func RunnerStatusPath(socket string) string {
	return filepath.Join(filepath.Dir(socket), "status", "worker.json")
}

func UnavailableRunnerStatus() protocol.WorkerStatus {
	return protocol.WorkerStatus{
		ID: "skill-runner", Kind: runnerStatusKind, NodeName: "Skill Sandbox Runner",
		State: "unavailable", Capabilities: []string{"skill_assessment"},
	}
}

func ReadRunnerStatus(socket string, now time.Time) protocol.WorkerStatus {
	fallback := UnavailableRunnerStatus()
	file, err := os.Open(RunnerStatusPath(socket))
	if err != nil {
		return fallback
	}
	defer file.Close()
	var status protocol.WorkerStatus
	if err := json.NewDecoder(io.LimitReader(file, 8<<10)).Decode(&status); err != nil ||
		status.Kind != runnerStatusKind || status.ID != fallback.ID || status.LastHeartbeat.IsZero() {
		return fallback
	}
	age := now.Sub(status.LastHeartbeat)
	if age > 20*time.Second || age < -5*time.Second {
		fallback.LastHeartbeat = status.LastHeartbeat
		return fallback
	}
	return status
}
