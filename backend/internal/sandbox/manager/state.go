package manager

import "github.com/UzJu/Axivow/backend/internal/sandbox/protocol"

var transitions = map[protocol.SandboxState][]protocol.SandboxState{
	protocol.StateRequested:  {protocol.StateScheduled, protocol.StateFailed, protocol.StateCancelled},
	protocol.StateScheduled:  {protocol.StateCreating, protocol.StateFailed, protocol.StateCancelled},
	protocol.StateCreating:   {protocol.StateRunning, protocol.StateFailed, protocol.StateCancelled},
	protocol.StateRunning:    {protocol.StateCompleted, protocol.StateFailed, protocol.StateTimedOut, protocol.StateCancelled, protocol.StateDestroying, protocol.StateDegraded, protocol.StateStopped},
	protocol.StateStopped:    {protocol.StateScheduled, protocol.StateDestroying},
	protocol.StateCompleted:  {protocol.StateDestroying},
	protocol.StateFailed:     {protocol.StateDestroying},
	protocol.StateTimedOut:   {protocol.StateDestroying},
	protocol.StateCancelled:  {protocol.StateDestroying},
	protocol.StateDegraded:   {protocol.StateDestroying, protocol.StateDestroyed},
	protocol.StateDestroying: {protocol.StateDestroyed, protocol.StateFailed},
}

func CanTransition(from, to protocol.SandboxState) bool {
	for _, candidate := range transitions[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

// WorkerLostState reflects the durability contract: tasks cannot resume, while
// user sessions are kept degraded for inspection instead of silently recreated.
func WorkerLostState(t protocol.SandboxType) protocol.SandboxState {
	if t == protocol.SandboxTask {
		return protocol.StateFailed
	}
	return protocol.StateDegraded
}
