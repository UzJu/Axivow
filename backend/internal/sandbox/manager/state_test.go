package manager

import (
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestTransitions(t *testing.T) {
	ok := [][2]protocol.SandboxState{
		{protocol.StateRequested, protocol.StateScheduled},
		{protocol.StateScheduled, protocol.StateCreating},
		{protocol.StateCreating, protocol.StateRunning},
		{protocol.StateRunning, protocol.StateCompleted},
		{protocol.StateRunning, protocol.StateStopped},
		{protocol.StateStopped, protocol.StateScheduled},
		{protocol.StateRunning, protocol.StateDestroying},
		{protocol.StateDestroying, protocol.StateDestroyed},
	}
	for _, p := range ok {
		if !CanTransition(p[0], p[1]) {
			t.Fatalf("应允许 %s → %s", p[0], p[1])
		}
	}
	if CanTransition(protocol.StateRequested, protocol.StateRunning) {
		t.Fatal("不允许跳过调度")
	}
	if got := WorkerLostState(protocol.SandboxTask); got != protocol.StateFailed {
		t.Fatalf("Task 丢失 Worker 应为 failed，实际 %s", got)
	}
}

func TestSelectWorkerDefaultsRunc(t *testing.T) {
	workers := []protocol.WorkerStatus{
		{ID: "w1", State: "ready", MaxSandboxes: 4, ActiveSandboxes: 1, Capabilities: []string{"task", "runc"}},
		{ID: "w2", State: "ready", MaxSandboxes: 4, ActiveSandboxes: 3, Capabilities: []string{"task", "runc"}},
		{ID: "w3", State: "unavailable", MaxSandboxes: 8, Capabilities: []string{"task", "runc"}},
	}
	got, err := SelectWorker(workers, protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512}, "")
	if err != nil || got.ID != "w1" {
		t.Fatalf("应选择负载最低的 w1，实际 %v %v", got.ID, err)
	}
	if _, err = SelectWorker(workers, protocol.ResourceSpec{}, "kata"); !errors.Is(err, ErrNoWorker) {
		t.Fatalf("没有 kata 能力应返回 ErrNoWorker，实际 %v", err)
	}
	full := []protocol.WorkerStatus{{ID: "w1", State: "ready", MaxSandboxes: 1, ActiveSandboxes: 1, Capabilities: []string{"task", "runc"}}}
	if _, err = SelectWorker(full, protocol.ResourceSpec{}, "runc"); !errors.Is(err, ErrNoCapacity) {
		t.Fatalf("应返回 ErrNoCapacity，实际 %v", err)
	}
}
