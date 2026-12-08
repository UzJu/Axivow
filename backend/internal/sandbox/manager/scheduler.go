package manager

import (
	"errors"
	"slices"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

var (
	ErrNoWorker           = errors.New("没有可用的 Sandbox Worker")
	ErrNoCapacity         = errors.New("Sandbox Worker 容量不足")
	ErrAssessmentConflict = errors.New("评估尝试已在进行或已结束")
)

// SelectWorker filters by the requested runtime capability first, then chooses
// the ready worker with the most free slots. Unknown runtime defaults to runc.
func SelectWorker(workers []protocol.WorkerStatus, need protocol.ResourceSpec, runtime string) (protocol.WorkerStatus, error) {
	if runtime == "" {
		runtime = "runc"
	}
	var best protocol.WorkerStatus
	found, matched := false, false
	for _, w := range workers {
		if w.State != "ready" || w.MaxSandboxes <= 0 || !slices.Contains(w.Capabilities, runtime) {
			continue
		}
		matched = true
		if w.ActiveSandboxes >= w.MaxSandboxes {
			continue
		}
		free := w.MaxSandboxes - w.ActiveSandboxes
		bestFree := best.MaxSandboxes - best.ActiveSandboxes
		if !found || free > bestFree || (free == bestFree && w.ID < best.ID) {
			best, found = w, true
		}
	}
	if found {
		return best, nil
	}
	if matched {
		return protocol.WorkerStatus{}, ErrNoCapacity
	}
	return protocol.WorkerStatus{}, ErrNoWorker
}

// SelectWorkerForType also requires the advertised sandbox type capability.
func SelectWorkerForType(workers []protocol.WorkerStatus, typ protocol.SandboxType, runtime string, needEgress bool, need protocol.ResourceSpec) (protocol.WorkerStatus, error) {
	filtered := make([]protocol.WorkerStatus, 0, len(workers))
	for _, w := range workers {
		if !slices.Contains(w.Capabilities, string(typ)) {
			continue
		}
		if needEgress && !slices.Contains(w.Capabilities, "egress") {
			continue
		}
		filtered = append(filtered, w)
	}
	return SelectWorker(filtered, need, runtime)
}
