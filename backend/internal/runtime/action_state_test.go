package runtime

import (
	"errors"
	"testing"
)

func TestActionStatusConstants(t *testing.T) {
	cases := map[ActionStatus]string{
		ActionPendingApproval:   "pending_approval",
		ActionApproved:          "approved",
		ActionDispatched:        "dispatched",
		ActionPartial:           "partial",
		ActionVerified:          "verified",
		ActionRecoveryRequested: "recovery_requested",
		ActionRecovering:        "recovering",
		ActionCancelled:         "cancelled",
		ActionDenied:            "denied",
		// Legacy constants must keep their wire values.
		ActionRequested:    "requested",
		ActionAuthorized:   "authorized",
		ActionSent:         "sent",
		ActionAcknowledged: "acknowledged",
		ActionExecuting:    "executing",
		ActionSucceeded:    "succeeded",
		ActionFailed:       "failed",
		ActionUnsupported:  "unsupported",
		ActionRecovered:    "recovered",
		ActionRolledBack:   "rolled_back",
		ActionExpired:      "expired",
	}
	for status, want := range cases {
		if string(status) != want {
			t.Fatalf("状态常量 %q，期望 %q", status, want)
		}
	}
}

func TestCanTransitionWhitelist(t *testing.T) {
	allowed := []struct {
		from ActionStatus
		to   ActionStatus
	}{
		{ActionRequested, ActionPendingApproval},
		{ActionRequested, ActionApproved},
		{ActionRequested, ActionDispatched},
		{ActionRequested, ActionSent},
		{ActionRequested, ActionCancelled},
		{ActionPendingApproval, ActionApproved},
		{ActionPendingApproval, ActionDenied},
		{ActionPendingApproval, ActionExpired},
		{ActionPendingApproval, ActionCancelled},
		{ActionApproved, ActionDispatched},
		{ActionApproved, ActionSent},
		{ActionApproved, ActionExpired},
		{ActionApproved, ActionCancelled},
		{ActionDispatched, ActionAcknowledged},
		{ActionDispatched, ActionFailed},
		{ActionDispatched, ActionUnsupported},
		{ActionDispatched, ActionExpired},
		{ActionDispatched, ActionPartial},
		{ActionSent, ActionAcknowledged},
		{ActionAcknowledged, ActionExecuting},
		{ActionAcknowledged, ActionFailed},
		{ActionAcknowledged, ActionUnsupported},
		{ActionAcknowledged, ActionExpired},
		{ActionAcknowledged, ActionPartial},
		{ActionExecuting, ActionSucceeded},
		{ActionExecuting, ActionPartial},
		{ActionExecuting, ActionFailed},
		{ActionExecuting, ActionUnsupported},
		{ActionExecuting, ActionExpired},
		{ActionSucceeded, ActionVerified},
		{ActionSucceeded, ActionRecoveryRequested},
		{ActionPartial, ActionRecoveryRequested},
		{ActionFailed, ActionRecoveryRequested},
		{ActionUnsupported, ActionRecoveryRequested},
		{ActionExpired, ActionRecoveryRequested},
		{ActionRecoveryRequested, ActionRecovering},
		{ActionRecoveryRequested, ActionCancelled},
		{ActionRecovering, ActionRecovered},
		{ActionRecovering, ActionFailed},
		{ActionRecovered, ActionVerified},
	}
	for _, tc := range allowed {
		if !CanTransition(tc.from, tc.to) {
			t.Fatalf("CanTransition(%q, %q) = false，期望 true", tc.from, tc.to)
		}
		if err := ValidateTransition(tc.from, tc.to); err != nil {
			t.Fatalf("ValidateTransition(%q, %q) = %v，期望 nil", tc.from, tc.to, err)
		}
	}
}

func TestCanTransitionRejectsIllegalMoves(t *testing.T) {
	rejected := []struct {
		from ActionStatus
		to   ActionStatus
	}{
		{ActionRequested, ActionSucceeded},
		{ActionRequested, ActionAcknowledged},
		{ActionPendingApproval, ActionDispatched},
		{ActionApproved, ActionAcknowledged},
		{ActionDispatched, ActionExecuting},
		{ActionDispatched, ActionSucceeded},
		{ActionAcknowledged, ActionSucceeded},
		{ActionExecuting, ActionAcknowledged},
		{ActionSucceeded, ActionFailed},
		{ActionSucceeded, ActionExecuting},
		{ActionPartial, ActionSucceeded},
		{ActionRecovering, ActionVerified},
		{ActionRecovered, ActionSucceeded},
		{ActionRolledBack, ActionRecovered},
	}
	for _, tc := range rejected {
		if CanTransition(tc.from, tc.to) {
			t.Fatalf("CanTransition(%q, %q) = true，期望 false", tc.from, tc.to)
		}
		err := ValidateTransition(tc.from, tc.to)
		if !errors.Is(err, ErrInvalidActionTransition) {
			t.Fatalf("ValidateTransition(%q, %q) = %v，期望 ErrInvalidActionTransition", tc.from, tc.to, err)
		}
	}
}

func TestCanTransitionTerminalStates(t *testing.T) {
	terminals := []ActionStatus{ActionDenied, ActionCancelled, ActionVerified}
	all := []ActionStatus{
		ActionRequested, ActionPendingApproval, ActionApproved, ActionDispatched,
		ActionSent, ActionAcknowledged, ActionExecuting, ActionSucceeded,
		ActionPartial, ActionFailed, ActionUnsupported, ActionExpired,
		ActionRecoveryRequested, ActionRecovering, ActionRecovered, ActionVerified,
		ActionRolledBack, ActionDenied, ActionCancelled,
	}
	for _, terminal := range terminals {
		for _, to := range all {
			if ActionStatusEquivalent(terminal, to) {
				continue
			}
			if CanTransition(terminal, to) {
				t.Fatalf("终态 %q 不应转到 %q", terminal, to)
			}
		}
		// Re-reporting the terminal state is an idempotent success.
		if !CanTransition(terminal, terminal) {
			t.Fatalf("重复上报终态 %q 应幂等成功", terminal)
		}
	}
}

func TestCanTransitionSameStateIsIdempotent(t *testing.T) {
	statuses := []ActionStatus{
		ActionRequested, ActionPendingApproval, ActionApproved, ActionDispatched,
		ActionSent, ActionAcknowledged, ActionExecuting, ActionSucceeded,
		ActionPartial, ActionFailed, ActionUnsupported, ActionExpired,
		ActionRecoveryRequested, ActionRecovering, ActionRecovered, ActionVerified,
		ActionRolledBack, ActionDenied, ActionCancelled,
	}
	for _, status := range statuses {
		if !CanTransition(status, status) {
			t.Fatalf("CanTransition(%q, %q) = false，期望幂等 true", status, status)
		}
		if err := ValidateTransition(status, status); err != nil {
			t.Fatalf("ValidateTransition(%q, %q) = %v，期望 nil", status, status, err)
		}
	}
}

func TestSentIsDispatchedAlias(t *testing.T) {
	if CanonicalActionStatus(ActionSent) != ActionDispatched {
		t.Fatalf("CanonicalActionStatus(sent) = %q，期望 dispatched", CanonicalActionStatus(ActionSent))
	}
	if CanonicalActionStatus(ActionDispatched) != ActionDispatched {
		t.Fatal("CanonicalActionStatus(dispatched) 不应被改写")
	}
	if !ActionStatusEquivalent(ActionSent, ActionDispatched) {
		t.Fatal("sent 与 dispatched 应视为同一状态")
	}
	if ActionStatusEquivalent(ActionSent, ActionAcknowledged) {
		t.Fatal("sent 与 acknowledged 不应视为同一状态")
	}
	// Both spellings share the same outgoing transitions.
	for _, to := range []ActionStatus{ActionAcknowledged, ActionFailed, ActionUnsupported, ActionExpired, ActionPartial} {
		if !CanTransition(ActionSent, to) || !CanTransition(ActionDispatched, to) {
			t.Fatalf("sent/dispatched -> %q 均应允许", to)
		}
	}
}

func TestValidateTransitionUnknownStatus(t *testing.T) {
	if CanTransition("unknown", ActionApproved) {
		t.Fatal("未知状态不应有出边")
	}
	if !CanTransition("unknown", "unknown") {
		t.Fatal("同一未知状态重复上报按幂等处理")
	}
}

func TestAuthorizedIsApprovedAlias(t *testing.T) {
	if CanonicalActionStatus(ActionAuthorized) != ActionApproved {
		t.Fatalf("CanonicalActionStatus(authorized) = %q，期望 approved", CanonicalActionStatus(ActionAuthorized))
	}
	if !ActionStatusEquivalent(ActionAuthorized, ActionApproved) {
		t.Fatal("authorized 与 approved 应视为同一状态")
	}
	if !CanTransition(ActionAuthorized, ActionDispatched) {
		t.Fatal("旧 authorized 行应能投递为 dispatched")
	}
}

func TestUpgradeMayReportFinalOutcomeDirectly(t *testing.T) {
	// A pre-delivery failure/expiry can be reported without a dispatched step.
	for _, from := range []ActionStatus{ActionRequested, ActionApproved} {
		for _, to := range []ActionStatus{ActionFailed, ActionExpired} {
			if !CanTransitionAction("upgrade", from, to) {
				t.Fatalf("upgrade %s -> %s 应允许", from, to)
			}
		}
	}
	// A delivered upgrade reports its final outcome directly.
	for _, from := range []ActionStatus{ActionDispatched, ActionSent} {
		for _, to := range []ActionStatus{ActionSucceeded, ActionFailed, ActionRolledBack, ActionExpired} {
			if !CanTransitionAction("upgrade", from, to) {
				t.Fatalf("upgrade %s -> %s 应允许", from, to)
			}
		}
	}
	// A kill switch or uninstall must still pass through acknowledged/executing.
	if CanTransitionAction("kill_switch", ActionDispatched, ActionSucceeded) {
		t.Fatal("非 upgrade 动作不得跳过 acknowledged/executing")
	}
	if CanTransitionAction("uninstall", ActionDispatched, ActionSucceeded) {
		t.Fatal("非 upgrade 动作不得跳过 acknowledged/executing")
	}
}
