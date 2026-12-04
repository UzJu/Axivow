package agentgrpc

import (
	"context"
	"errors"
	"strings"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// mapActionResultStatus maps the Agent-reported ActionResult status. An
// unspecified status is not evidence of an outcome and is ignored.
func mapActionResultStatus(s agentv1.ActionStatus) (runtime.ActionStatus, bool) {
	switch s {
	case agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED:
		return runtime.ActionAcknowledged, true
	case agentv1.ActionStatus_ACTION_STATUS_EXECUTING:
		return runtime.ActionExecuting, true
	case agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED:
		return runtime.ActionSucceeded, true
	case agentv1.ActionStatus_ACTION_STATUS_FAILED:
		return runtime.ActionFailed, true
	case agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED:
		return runtime.ActionUnsupported, true
	case agentv1.ActionStatus_ACTION_STATUS_RECOVERED:
		return runtime.ActionRecovered, true
	case agentv1.ActionStatus_ACTION_STATUS_PARTIAL:
		return runtime.ActionPartial, true
	case agentv1.ActionStatus_ACTION_STATUS_EXPIRED:
		return runtime.ActionExpired, true
	case agentv1.ActionStatus_ACTION_STATUS_VERIFIED:
		return runtime.ActionVerified, true
	default:
		return "", false
	}
}

// handleActionResult records agent reports. An independent operator supplies
// the final uninstall evidence through the platform verification API.
func (s *Server) handleActionResult(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.ActionResult) error {
	if result == nil || result.CommandId == "" || s.runtime == nil {
		return nil
	}
	status, ok := mapActionResultStatus(result.Status)
	if !ok {
		return nil
	}
	action, err := s.runtime.GetAction(ctx, inst.OrganizationID, result.CommandId)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// An Agent may only report on actions assigned to its own endpoint. Session
	// and agent targets are resolved to their owning endpoint; a native agent
	// instance is only accepted when delivery recorded its installation binding.
	assigned, err := s.actionAssignedToEndpoint(ctx, inst, action)
	if err != nil {
		return err
	}
	if !assigned {
		return nil
	}
	// Upgrades report through UpgradeResult; an ActionResult is not a valid
	// success channel for them.
	if action.Type == "upgrade" {
		return nil
	}
	if action.Type == "uninstall" {
		return s.applyUninstallResult(ctx, inst, action, result, status)
	}
	// An Agent acknowledgement proves the command reached the endpoint even if
	// the delivery loop has not yet committed MarkActionDelivered. Record that
	// delivery evidence first so the strict lifecycle can accept the result
	// without weakening requested/approved -> acknowledged.
	if requiresDeliveredBeforeResult(status) && action.Status != "" &&
		runtime.CanTransition(action.Status, runtime.ActionDispatched) &&
		!runtime.ActionStatusEquivalent(action.Status, runtime.ActionDispatched) {
		action, err = s.runtime.TransitionAction(ctx, inst.OrganizationID, action.ID,
			action.Status, runtime.ActionDispatched, "agent_grpc", inst.InstallationID,
			"delivery_observed", nil)
		if err != nil {
			return err
		}
	}
	// A late result for a terminal action, or a result for an action that was
	// never delivered, is not evidence of a new outcome. Ignore it instead of
	// failing the stream; the immutable action timeline is unchanged. An empty
	// status is a fake/legacy row and is left to the store's compatibility path.
	if action.Status != "" {
		action, err = s.advanceToFinalResult(ctx, inst, action, status)
		if err != nil {
			return err
		}
		if !runtime.CanTransitionAction(action.Type, action.Status, status) {
			return nil
		}
	}
	if _, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason); err != nil {
		return err
	}
	if action.Type == "recover" {
		return s.applyRecoverResult(ctx, inst, action, result, status)
	}
	return nil
}

func (s *Server) applyUninstallResult(ctx context.Context, inst inventory.AgentInstallation, action runtime.Action, result *agentv1.ActionResult, status runtime.ActionStatus) error {
	binding, ok := s.runtime.(interface {
		UninstallDispatchMatches(context.Context, string, string, string, string) (bool, error)
	})
	if !ok {
		return nil
	}
	auth, _ := authContextFrom(ctx)
	bound, err := binding.UninstallDispatchMatches(ctx, inst.OrganizationID, action.ID, inst.InstallationID, auth.TokenHash)
	if err != nil || !bound {
		return err
	}
	current := runtime.CanonicalActionStatus(action.Status)
	if current == runtime.ActionApproved || current == runtime.ActionAuthorized {
		// A frame can be answered before the delivery loop records its send.
		if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, action.ID); err != nil {
			return err
		}
		latest, err := s.runtime.GetAction(ctx, inst.OrganizationID, action.ID)
		if err != nil {
			return err
		}
		current = runtime.CanonicalActionStatus(latest.Status)
	}
	// Delivery must have passed the approval gate before the endpoint can report.
	switch current {
	case runtime.ActionDispatched, runtime.ActionAcknowledged, runtime.ActionExecuting, runtime.ActionSucceeded, runtime.ActionVerified, runtime.ActionPartial, runtime.ActionFailed, runtime.ActionUnsupported:
	default:
		return nil
	}
	var endpointStatus inventory.EndpointStatus
	reason := result.GetReason()
	switch status {
	case runtime.ActionAcknowledged, runtime.ActionExecuting:
		endpointStatus = inventory.EndpointUninstalling
	case runtime.ActionSucceeded, runtime.ActionVerified:
		// The reporting process cannot attest its own exit. Older agents
		// sent verified after checking files/unit registration alone.
		status = runtime.ActionPartial
		reason = "端点报告清理完成，缺少服务及进程退出后的独立核验。"
		endpointStatus = inventory.EndpointUninstallUnconfirmed
	case runtime.ActionPartial:
		endpointStatus = inventory.EndpointUninstallPartial
	case runtime.ActionFailed:
		endpointStatus = inventory.EndpointUninstallFailed
		if uninstallPartiallyFailed(reason) {
			endpointStatus = inventory.EndpointUninstallPartial
		}
	case runtime.ActionUnsupported:
		endpointStatus = inventory.EndpointUninstallFailed
	default:
		return nil
	}
	if current == status || !runtime.CanTransitionAction(action.Type, current, status) {
		return nil
	}
	payload := map[string]any{"endpoint_status": string(endpointStatus)}
	if result.GetEvidence().GetEvidenceType() == "uninstall_pending_reboot" {
		payload["pending_reboot"] = true
	}
	_, err = s.runtime.TransitionAction(ctx, inst.OrganizationID, action.ID, current, status, "agent", inst.InstallationID, reason, payload)
	return err
}

// applyRecoverResult propagates a recover command outcome onto the original
// action. The original only leaves recovery_requested on an Agent-confirmed
// success/partial; a failed/unsupported recover keeps it at recovery_requested
// and never fabricates recovered. Late results for an original action that has
// already left recovery_requested are ignored.
func (s *Server) applyRecoverResult(ctx context.Context, inst inventory.AgentInstallation, recoverAction runtime.Action, result *agentv1.ActionResult, status runtime.ActionStatus) error {
	originalID := strings.TrimSpace(recoverAction.Parameters["original_action_id"])
	if originalID == "" {
		return nil
	}
	original, err := s.runtime.GetAction(ctx, inst.OrganizationID, originalID)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if runtime.CanonicalActionStatus(original.Status) != runtime.ActionRecoveryRequested {
		if s.logger != nil {
			s.logger.Warn("忽略迟到的恢复结果：原动作已不在 recovery_requested",
				"original_action_id", originalID,
				"original_status", original.Status,
				"recover_action_id", recoverAction.ID,
				"status", status)
		}
		return nil
	}
	reason := strings.TrimSpace(result.Reason)
	switch status {
	case runtime.ActionSucceeded, runtime.ActionPartial, runtime.ActionRecovered:
		if _, err := s.runtime.TransitionAction(ctx, inst.OrganizationID, originalID,
			runtime.ActionRecoveryRequested, runtime.ActionRecovering, "agent_grpc", inst.InstallationID,
			"recovery_started", nil); err != nil {
			if errors.Is(err, runtime.ErrActionStateConflict) || errors.Is(err, runtime.ErrInvalidActionTransition) {
				if s.logger != nil {
					s.logger.Warn("忽略非法的原动作恢复起始转换", "original_action_id", originalID, "error", err)
				}
				return nil
			}
			return err
		}
		if reason == "" {
			reason = "Agent 报告恢复完成"
		}
		evidence := map[string]any{
			"recover_action_id": recoverAction.ID,
			"recovery_status":   string(status),
			"partial":           status == runtime.ActionPartial,
			"verified":          false,
		}
		if _, err := s.runtime.TransitionAction(ctx, inst.OrganizationID, originalID,
			runtime.ActionRecovering, runtime.ActionRecovered, "agent_grpc", inst.InstallationID,
			reason, evidence); err != nil {
			if errors.Is(err, runtime.ErrActionStateConflict) || errors.Is(err, runtime.ErrInvalidActionTransition) {
				if s.logger != nil {
					s.logger.Warn("忽略非法的原动作恢复完成转换", "original_action_id", originalID, "error", err)
				}
				return nil
			}
			return err
		}
		return nil
	case runtime.ActionFailed, runtime.ActionUnsupported:
		// The original stays at recovery_requested; the recover action's own
		// failed/unsupported status and reason record why. The state machine has
		// no "recovery failed" edge, so nothing is written to the original.
		if s.logger != nil {
			s.logger.Warn("恢复命令未成功，原动作保持 recovery_requested",
				"original_action_id", originalID,
				"recover_action_id", recoverAction.ID,
				"status", status,
				"reason", reason)
		}
		return nil
	default:
		// Intermediate reports (acknowledged/executing) are delivery evidence,
		// not recovery evidence.
		return nil
	}
}

// advanceToFinalResult records the lifecycle stages implied by an Agent's final
// result. The Agent reports one final ActionResult rather than separate
// acknowledged/executing frames; each inferred stage is written with the
// agent_grpc actor and an explicit reason so the timeline stays auditable and
// the strict transition table is preserved.
func (s *Server) advanceToFinalResult(ctx context.Context, inst inventory.AgentInstallation, action runtime.Action, target runtime.ActionStatus) (runtime.Action, error) {
	if action.Status == "" {
		return action, nil
	}
	var path []runtime.ActionStatus
	switch runtime.CanonicalActionStatus(target) {
	case runtime.ActionSucceeded:
		path = []runtime.ActionStatus{runtime.ActionAcknowledged, runtime.ActionExecuting, runtime.ActionSucceeded}
	case runtime.ActionVerified:
		path = []runtime.ActionStatus{runtime.ActionAcknowledged, runtime.ActionExecuting, runtime.ActionSucceeded, runtime.ActionVerified}
	default:
		return action, nil
	}
	for _, next := range path {
		if runtime.ActionStatusEquivalent(action.Status, next) {
			continue
		}
		if !runtime.CanTransitionAction(action.Type, action.Status, next) {
			return action, nil
		}
		updated, err := s.runtime.TransitionAction(ctx, inst.OrganizationID, action.ID,
			action.Status, next, "agent_grpc", inst.InstallationID, "agent_final_result", nil)
		if err != nil {
			return action, err
		}
		action = updated
	}
	return action, nil
}

// actionAssignedToEndpoint reports whether an action belongs to the reporting
// Agent's endpoint. endpoint targets match directly; session targets resolve
// through the session row; agent targets match the installation ID or the
// installation binding recorded at delivery time.
func (s *Server) actionAssignedToEndpoint(ctx context.Context, inst inventory.AgentInstallation, action runtime.Action) (bool, error) {
	switch action.TargetType {
	case "endpoint":
		return action.TargetID == inst.EndpointID, nil
	case "session":
		session, err := s.runtime.GetAgentSession(ctx, inst.OrganizationID, action.TargetID)
		if errors.Is(err, runtime.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return session.EndpointID == inst.EndpointID, nil
	case "agent":
		if action.TargetID == inst.InstallationID ||
			action.Parameters["agent_installation_id"] == inst.InstallationID {
			return true, nil
		}
		if s.inventory == nil {
			return false, nil
		}
		other, err := s.inventory.GetAgentInstallation(ctx, action.TargetID)
		if err != nil {
			// A native agent instance ID does not resolve through the
			// installation table; without the delivery binding it is not proof
			// that this endpoint owns the target.
			return false, nil
		}
		return other.InstallationID == inst.InstallationID && other.EndpointID == inst.EndpointID, nil
	default:
		return false, nil
	}
}

// requiresDeliveredBeforeResult reports whether an Agent result is evidence
// that the command was already delivered. A direct failed/unsupported report
// can be a pre-delivery validation failure and is allowed from requested or
// approved; every other result must follow the dispatched state.
func requiresDeliveredBeforeResult(status runtime.ActionStatus) bool {
	switch status {
	case runtime.ActionAcknowledged, runtime.ActionExecuting, runtime.ActionSucceeded,
		runtime.ActionPartial, runtime.ActionVerified, runtime.ActionRecovered:
		return true
	default:
		return false
	}
}

// uninstallPartiallyFailed reports whether a failed uninstall removed only
// part of the Axivow-owned components and can be retried from the endpoint.
func uninstallPartiallyFailed(reason string) bool {
	return strings.Contains(strings.ToLower(reason), "partial")
}
