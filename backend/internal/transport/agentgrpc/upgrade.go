package agentgrpc

import (
	"context"
	"errors"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// mapUpgradeOutcome maps an Agent-reported upgrade outcome to the terminal
// control-action status. Intermediate stages carry no outcome and are ignored.
func mapUpgradeOutcome(outcome agentv1.UpgradeOutcome) (runtime.ActionStatus, bool) {
	switch outcome {
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED:
		return runtime.ActionSucceeded, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED:
		return runtime.ActionFailed, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK:
		return runtime.ActionRolledBack, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED:
		return runtime.ActionExpired, true
	default:
		return "", false
	}
}

// handleUpgradeResult records the Agent-reported upgrade outcome. Only an
// explicit SUCCEEDED result marks the upgrade action succeeded; rolled back
// and expired outcomes are terminal but distinct from success. Rollout-sourced
// actions additionally advance their target and the endpoint status.
func (s *Server) handleUpgradeResult(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.UpgradeResult) error {
	if result == nil || result.JobId == "" || s.runtime == nil {
		return nil
	}
	action, err := s.runtime.GetAction(ctx, inst.OrganizationID, result.JobId)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if action.Type != "upgrade" || action.TargetType != "endpoint" || action.TargetID != inst.EndpointID {
		return nil
	}
	if status, ok := mapUpgradeOutcome(result.Outcome); ok {
		// A final SUCCEEDED/ROLLED_BACK report proves the offer reached the
		// Agent; record delivery first so the final transition is grounded in a
		// dispatched state rather than skipping lifecycle evidence.
		if (status == runtime.ActionSucceeded || status == runtime.ActionRolledBack) &&
			runtime.CanTransition(action.Status, runtime.ActionDispatched) &&
			!runtime.ActionStatusEquivalent(action.Status, runtime.ActionDispatched) {
			action, err = s.runtime.TransitionAction(ctx, inst.OrganizationID, action.ID,
				action.Status, runtime.ActionDispatched, "agent_grpc", inst.InstallationID,
				"upgrade_result_observed", nil)
			if err != nil {
				return err
			}
		}
		if _, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason); err != nil {
			return err
		}
	}
	return s.recordRolloutProgress(ctx, inst, result)
}
