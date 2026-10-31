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
	default:
		return "", false
	}
}

// handleActionResult records the agent-reported outcome. A command is never
// marked succeeded unless the agent reports SUCCEEDED, and an uninstall only
// moves the endpoint to uninstalled after that explicit confirmation.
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
	// An Agent may only report on actions assigned to its own endpoint.
	if action.TargetType != "endpoint" || action.TargetID != inst.EndpointID {
		return nil
	}
	// Upgrades report through UpgradeResult; an ActionResult is not a valid
	// success channel for them.
	if action.Type == "upgrade" {
		return nil
	}
	if _, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason); err != nil {
		return err
	}
	if action.Type != "uninstall" || s.inventory == nil {
		return nil
	}
	switch result.Status {
	case agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED:
		// SetEndpointStatus also clears the installation token for uninstalled
		// endpoints, so a removed Agent cannot authenticate again.
		return s.inventory.SetEndpointStatus(ctx, inst.OrganizationID, inst.EndpointID, inventory.EndpointUninstalled)
	case agentv1.ActionStatus_ACTION_STATUS_FAILED:
		// Partial cleanup is recoverable and must never be shown as uninstalled.
		target := inventory.EndpointUninstallFailed
		if uninstallPartiallyFailed(result.Reason) {
			target = inventory.EndpointUninstallPartial
		}
		return s.inventory.SetEndpointStatus(ctx, inst.OrganizationID, inst.EndpointID, target)
	default:
		// acknowledged/executing/unsupported keep the current endpoint state.
		return nil
	}
}

// uninstallPartiallyFailed reports whether a failed uninstall removed only
// part of the Axivow-owned components and can be retried from the endpoint.
func uninstallPartiallyFailed(reason string) bool {
	return strings.Contains(strings.ToLower(reason), "partial")
}
