package agentgrpc

import (
	"context"
	"errors"
	"strings"
	"time"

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

// upgradeOutcomeName renders the proto enum as a lower-case outcome word
// ("succeeded", "failed", "rolled_back", "expired"). Unspecified returns "".
func upgradeOutcomeName(outcome agentv1.UpgradeOutcome) string {
	name := strings.TrimPrefix(outcome.String(), "UPGRADE_OUTCOME_")
	if name == "UNSPECIFIED" || name == outcome.String() {
		return ""
	}
	return strings.ToLower(name)
}

// upgradeProgressEvidence turns one Agent report into the durable progress
// record the console reads. Intermediate stages keep the action non-terminal;
// the terminal outcome is applied separately by the state machine.
func upgradeProgressEvidence(result *agentv1.UpgradeResult) map[string]any {
	evidence := map[string]any{
		"reported_at": time.Now().UTC().Format(time.RFC3339Nano),
	}
	if stage := upgradeStageName(result.Stage); stage != "" {
		evidence["stage"] = stage
	}
	if outcome := upgradeOutcomeName(result.Outcome); outcome != "" {
		evidence["outcome"] = outcome
	}
	if reason := strings.TrimSpace(result.Reason); reason != "" {
		evidence["reason"] = reason
	}
	if v := strings.TrimSpace(result.FromVersion); v != "" {
		evidence["from_version"] = v
	}
	if v := strings.TrimSpace(result.ToVersion); v != "" {
		evidence["to_version"] = v
	}
	return evidence
}

// recordDeliveryObservation advances an action the Agent already reported on to
// dispatched when the delivery loop has not committed that transition yet.
// Both paths write the same row concurrently, so losing the race to the
// delivery loop is expected: a stale-expectation conflict is resolved by
// re-reading the action instead of failing the Agent's stream.
func (s *Server) recordDeliveryObservation(ctx context.Context, inst inventory.AgentInstallation, action runtime.Action, reason string) (runtime.Action, error) {
	if action.Status == "" || runtime.ActionStatusEquivalent(action.Status, runtime.ActionDispatched) ||
		!runtime.CanTransition(action.Status, runtime.ActionDispatched) {
		return action, nil
	}
	updated, err := s.runtime.TransitionAction(ctx, inst.OrganizationID, action.ID,
		action.Status, runtime.ActionDispatched, "agent_grpc", inst.InstallationID, reason, nil)
	if err == nil {
		return updated, nil
	}
	if errors.Is(err, runtime.ErrActionStateConflict) {
		return s.runtime.GetAction(ctx, inst.OrganizationID, action.ID)
	}
	return runtime.Action{}, err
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
	// Progress evidence is written for every report, including intermediate
	// stages, so the console can show downloading/applying before the outcome.
	// Evidence is best-effort: failing it must never drop the result itself.
	if evidence := upgradeProgressEvidence(result); len(evidence) > 0 {
		if _, err := s.runtime.RecordActionEvidence(ctx, inst.OrganizationID, action.ID, evidence); err != nil &&
			!errors.Is(err, runtime.ErrNotFound) {
			s.logger.Warn("记录升级进度失败", "action_id", action.ID, "error", err)
		}
	}
	if status, ok := mapUpgradeOutcome(result.Outcome); ok {
		// A final SUCCEEDED/ROLLED_BACK report proves the offer reached the
		// Agent; record delivery first so the final transition is grounded in a
		// dispatched state rather than skipping lifecycle evidence.
		if status == runtime.ActionSucceeded || status == runtime.ActionRolledBack {
			action, err = s.recordDeliveryObservation(ctx, inst, action, "upgrade_result_observed")
			if err != nil {
				return err
			}
		}
		if _, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason); err != nil {
			// A late result for an action that already reached a terminal state
			// (for example offer expiry) is not new evidence and must not break
			// the Agent stream.
			if errors.Is(err, runtime.ErrInvalidActionTransition) ||
				errors.Is(err, runtime.ErrActionStateConflict) {
				s.logger.Warn("忽略迟到的升级结果", "action_id", action.ID, "status", string(status), "error", err)
			} else {
				return err
			}
		}
	}
	return s.recordRolloutProgress(ctx, inst, result)
}
