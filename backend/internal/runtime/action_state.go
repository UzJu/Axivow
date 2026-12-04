package runtime

import (
	"errors"
	"fmt"
	"time"
)

// ControlAction lifecycle states introduced by the runtime-protection plan.
// The legacy constants in runtime.go are kept for wire/DB compatibility.
const (
	// ActionPendingApproval means the action is waiting for an approval grant.
	ActionPendingApproval ActionStatus = "pending_approval"
	// ActionApproved means an approval grant exists and the action may be
	// dispatched.
	ActionApproved ActionStatus = "approved"
	// ActionDispatched is the canonical name of the state that legacy rows
	// store as "sent".
	ActionDispatched ActionStatus = "dispatched"
	// ActionPartial means only part of a multi-target/multi-process command
	// succeeded.
	ActionPartial ActionStatus = "partial"
	// ActionVerified means independent post-check evidence exists; it is not
	// just an Agent claim.
	ActionVerified ActionStatus = "verified"
	// ActionRecoveryRequested means an outcome needing recovery was observed
	// and a recovery command has been requested.
	ActionRecoveryRequested ActionStatus = "recovery_requested"
	// ActionRecovering means the recovery command is executing.
	ActionRecovering ActionStatus = "recovering"
	// ActionCancelled is a terminal state for an operator-cancelled action.
	ActionCancelled ActionStatus = "cancelled"
	// ActionDenied is a terminal state for an approval that was denied.
	ActionDenied ActionStatus = "denied"
)

// Action event types stored in control_action_events.
const (
	ActionEventStatusTransition = "status_transition"
)

var (
	// ErrInvalidActionTransition is returned when a state transition is not in
	// the whitelist.
	ErrInvalidActionTransition = errors.New("runtime: invalid action transition")
	// ErrActionStateConflict is returned when the caller's expected "from"
	// state does not match the persisted state (a concurrent writer moved it).
	ErrActionStateConflict = errors.New("runtime: action state conflict")
)

// ActionEvent is one append-only entry in a control action's timeline.
type ActionEvent struct {
	ID             int64          `json:"id"`
	OrganizationID string         `json:"-"`
	ActionID       string         `json:"action_id"`
	Seq            int64          `json:"seq"`
	EventType      string         `json:"event_type"`
	FromStatus     ActionStatus   `json:"from_status"`
	ToStatus       ActionStatus   `json:"to_status"`
	ActorType      string         `json:"actor_type"`
	ActorID        string         `json:"actor_id"`
	Reason         string         `json:"reason"`
	Payload        map[string]any `json:"payload,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

// allowedActionTransitions is the transition whitelist. Keys and values are
// canonical statuses: "sent" is normalized to "dispatched" before lookup.
var allowedActionTransitions = map[ActionStatus]map[ActionStatus]struct{}{
	ActionRequested: {
		ActionPendingApproval: {},
		ActionApproved:        {},
		ActionDispatched:      {},
		// An Agent can report a validation/delivery failure before the backend
		// observes the command as dispatched. Those outcomes are terminal and
		// must not leave the action stuck in "requested".
		ActionFailed:      {},
		ActionUnsupported: {},
		ActionExpired:     {},
		ActionCancelled:   {},
	},
	ActionPendingApproval: {
		ActionApproved:  {},
		ActionDenied:    {},
		ActionExpired:   {},
		ActionCancelled: {},
	},
	ActionApproved: {
		ActionDispatched:  {},
		ActionFailed:      {},
		ActionUnsupported: {},
		ActionExpired:     {},
		ActionCancelled:   {},
	},
	ActionDispatched: {
		ActionAcknowledged: {},
		ActionFailed:       {},
		ActionUnsupported:  {},
		ActionExpired:      {},
		ActionPartial:      {},
	},
	ActionAcknowledged: {
		ActionExecuting:   {},
		ActionFailed:      {},
		ActionUnsupported: {},
		ActionExpired:     {},
		ActionPartial:     {},
	},
	ActionExecuting: {
		ActionSucceeded:   {},
		ActionPartial:     {},
		ActionFailed:      {},
		ActionUnsupported: {},
		ActionExpired:     {},
	},
	ActionSucceeded: {
		ActionVerified:          {},
		ActionRecoveryRequested: {},
	},
	ActionPartial: {
		ActionRecoveryRequested: {},
	},
	ActionFailed: {
		ActionRecoveryRequested: {},
	},
	ActionUnsupported: {
		ActionRecoveryRequested: {},
	},
	ActionExpired: {
		ActionRecoveryRequested: {},
	},
	ActionRecoveryRequested: {
		ActionRecovering: {},
		ActionCancelled:  {},
	},
	ActionRecovering: {
		ActionRecovered: {},
		ActionFailed:    {},
	},
	ActionRecovered: {
		ActionVerified: {},
	},
	// denied, cancelled and verified are terminal: no outgoing transitions.
	ActionDenied:    {},
	ActionCancelled: {},
	ActionVerified:  {},
	// rolled_back has no outgoing transitions either; it is a legacy terminal
	// outcome reported by the Agent.
	ActionRolledBack: {},
}

// CanonicalActionStatus normalizes legacy aliases. "sent" is the compatibility
// alias of "dispatched"; "authorized" is the legacy alias of "approved".
// Rows written before the approval lifecycle shipped may still carry either
// value, so both must participate in the same transition table.
func CanonicalActionStatus(status ActionStatus) ActionStatus {
	switch status {
	case ActionSent:
		return ActionDispatched
	case ActionAuthorized:
		return ActionApproved
	default:
		return status
	}
}

// ActionStatusEquivalent reports whether two statuses name the same state,
// treating "sent" and "dispatched" as aliases.
func ActionStatusEquivalent(a, b ActionStatus) bool {
	return CanonicalActionStatus(a) == CanonicalActionStatus(b)
}

// CanTransition reports whether from -> to is allowed by the whitelist. A
// repeated report of the current state (from == to) is an idempotent success
// and does not require a transition.
func CanTransition(from, to ActionStatus) bool {
	from = CanonicalActionStatus(from)
	to = CanonicalActionStatus(to)
	if from == to {
		return true
	}
	allowed, ok := allowedActionTransitions[from]
	if !ok {
		return false
	}
	_, ok = allowed[to]
	return ok
}

// ValidateTransition returns ErrInvalidActionTransition when the transition is
// not allowed. Repeating the current state is valid and idempotent.
func ValidateTransition(from, to ActionStatus) error {
	if CanTransition(from, to) {
		return nil
	}
	return fmt.Errorf("%w: %s -> %s", ErrInvalidActionTransition, from, to)
}

// CanTransitionAction applies the lifecycle whitelist with the action type in
// scope. Upgrades are the one exception: an Agent reports the final upgrade
// outcome directly after the offer was delivered, so requiring synthetic
// acknowledged/executing events would fabricate state. Every other action uses
// the strict status-only table.
func CanTransitionAction(actionType string, from, to ActionStatus) bool {
	if actionType == "uninstall" && CanonicalActionStatus(to) == ActionVerified {
		switch CanonicalActionStatus(from) {
		case ActionDispatched, ActionAcknowledged, ActionExecuting, ActionPartial, ActionFailed, ActionExpired:
			return true
		}
	}
	if actionType == "upgrade" {
		from = CanonicalActionStatus(from)
		to = CanonicalActionStatus(to)
		if from == to {
			return true
		}
		switch from {
		case ActionRequested, ActionApproved:
			return to == ActionDispatched || to == ActionFailed || to == ActionExpired
		case ActionDispatched, ActionAcknowledged, ActionExecuting:
			// Upgrades report SUCCEEDED/ROLLED_BACK/FAILED/EXPIRED directly and
			// do not emit the tool-like acknowledged/executing sequence.
			return to == ActionSucceeded || to == ActionFailed ||
				to == ActionRolledBack || to == ActionExpired
		}
		return false
	}
	return CanTransition(from, to)
}
