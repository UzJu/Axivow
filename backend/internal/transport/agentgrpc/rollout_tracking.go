package agentgrpc

import (
	"context"
	"fmt"
	"strings"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// upgradeDetailLimit bounds error_detail copied from an untrusted Agent reason.
const upgradeDetailLimit = 200

// rolloutTracker records rollout progress reported by the Agent. The rollout
// domain owns ordering and the restarted→verified invariant.
type rolloutTracker interface {
	MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error)
	RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p rollout.TargetProgress) (bool, error)
	ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, agentVersion string) (int, error)
}

// allowedUpgradeStages is the allowlist of stage names the rollout domain
// accepts. Unknown values are rejected at this boundary instead of being
// persisted as target state.
var allowedUpgradeStages = map[string]bool{
	"offered":     true,
	"downloading": true,
	"verifying":   true,
	"applying":    true,
}

// allowedUpgradeErrorCodes is the allowlist of target error codes. The codes
// are assigned here from fixed outcomes; Agent text never becomes a code
// unless it exactly matches a stable code in this set.
var allowedUpgradeErrorCodes = map[string]bool{
	"":                         true,
	"below_min_source_version": true,
	"downgrade_rejected":       true,
	"signature_invalid":        true,
	"offer_expired":            true,
	"artifact_digest_mismatch": true,
	"apply_failed":             true,
	"health_check_failed":      true,
	"upgrade_failed":           true,
	"rolled_back":              true,
}

// stableUpgradeErrorCodes are the Agent-supplied reasons that may be copied
// verbatim into target.error_code. Other text stays in error_detail only.
var stableUpgradeErrorCodes = map[string]bool{
	"below_min_source_version": true,
	"downgrade_rejected":       true,
	"signature_invalid":        true,
	"offer_expired":            true,
	"artifact_digest_mismatch": true,
}

// upgradeErrorCode maps an Agent-supplied reason to a stored error code. Only
// exact matches of the stable allowlist are promoted; a free-form reason falls
// back to the generic upgrade_failed and remains in error_detail.
func upgradeErrorCode(reason string) string {
	code := strings.TrimSpace(reason)
	if stableUpgradeErrorCodes[code] {
		return code
	}
	return "upgrade_failed"
}

// WithRolloutTracking wires the rollout domain service. Without it, upgrade
// results only update the control action (legacy single-endpoint behavior).
func WithRolloutTracking(tracker rolloutTracker) Option {
	return func(s *Server) { s.rollouts = tracker }
}

// mapUpgradeReport translates an Agent report into a target progress update.
// Final outcomes win over stage-only reports.
func mapUpgradeReport(result *agentv1.UpgradeResult) (rollout.TargetProgress, bool) {
	if result == nil {
		return rollout.TargetProgress{}, false
	}
	stage := upgradeStageName(result.Stage)
	switch result.Outcome {
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED:
		return rollout.TargetProgress{Status: "restarted", Stage: stage}, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED:
		return rollout.TargetProgress{Status: "failed", Stage: stage, ErrorCode: upgradeErrorCode(result.Reason), ErrorDetail: sanitizeUpgradeDetail(result.Reason)}, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK:
		return rollout.TargetProgress{Status: "rolled_back", Stage: stage, ErrorCode: upgradeErrorCode(result.Reason), ErrorDetail: sanitizeUpgradeDetail(result.Reason)}, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED:
		return rollout.TargetProgress{Status: "failed", Stage: stage, ErrorCode: "offer_expired", ErrorDetail: sanitizeUpgradeDetail(result.Reason)}, true
	}
	switch result.Stage {
	case agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED:
		return rollout.TargetProgress{Status: "acknowledged", Stage: "offered"}, true
	case agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING:
		return rollout.TargetProgress{Status: "downloading", Stage: "downloading"}, true
	case agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING:
		return rollout.TargetProgress{Status: "applying", Stage: "verifying"}, true
	case agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING:
		return rollout.TargetProgress{Status: "applying", Stage: "applying"}, true
	}
	return rollout.TargetProgress{}, false
}

func upgradeStageName(stage agentv1.UpgradeStage) string {
	switch stage {
	case agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED:
		return "offered"
	case agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING:
		return "downloading"
	case agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING:
		return "verifying"
	case agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING:
		return "applying"
	default:
		return ""
	}
}

// sanitizeUpgradeDetail collapses whitespace and truncates to a bounded,
// single-line string. The reason is Agent-controlled and never trusted as a
// path or credential-free field.
func sanitizeUpgradeDetail(reason string) string {
	clean := strings.Join(strings.Fields(reason), " ")
	runes := []rune(clean)
	if len(runes) > upgradeDetailLimit {
		return string(runes[:upgradeDetailLimit])
	}
	return clean
}

func endpointStatusForTarget(targetStatus string) (inventory.EndpointStatus, bool) {
	switch targetStatus {
	case "restarted":
		return inventory.EndpointUpgrading, true
	case "failed":
		return inventory.EndpointUpgradeFailed, true
	case "rolled_back":
		return inventory.EndpointRollback, true
	default:
		return "", false
	}
}

func (s *Server) markTargetOffered(ctx context.Context, inst inventory.AgentInstallation, actionID string) error {
	if s.rollouts == nil {
		return nil
	}
	if _, err := s.rollouts.MarkTargetOffered(ctx, inst.OrganizationID, actionID); err != nil {
		return fmt.Errorf("标记 rollout target 已投递: %w", err)
	}
	return nil
}

func (s *Server) recordRolloutProgress(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.UpgradeResult) error {
	if s.rollouts == nil {
		return nil
	}
	progress, ok := mapUpgradeReport(result)
	if !ok {
		// An unrecognized stage/outcome must not error the stream or persist
		// anything; the control action status path still ran independently.
		s.logger.Warn("忽略无法识别的升级报告",
			"job_id", result.JobId, "stage", result.Stage.String(), "outcome", result.Outcome.String())
		return nil
	}
	if !allowedUpgradeStages[progress.Stage] || !allowedUpgradeErrorCodes[progress.ErrorCode] {
		s.logger.Warn("拒绝越界的升级报告",
			"job_id", result.JobId, "stage", progress.Stage, "error_code", progress.ErrorCode)
		return nil
	}
	tracked, err := s.rollouts.RecordTargetResultByAction(ctx, inst.OrganizationID, result.JobId, progress)
	if err != nil {
		return fmt.Errorf("回写 rollout target %s: %w", result.JobId, err)
	}
	if !tracked {
		// The action either does not belong to a rollout or its target is
		// already terminal (for example a late result for a skipped target).
		// Either way the stream stays healthy; the report is simply ignored.
		s.logger.Debug("升级结果不推进任何 rollout target",
			"job_id", result.JobId, "target_status", progress.Status)
		return nil
	}
	status, ok := endpointStatusForTarget(progress.Status)
	if !ok {
		return nil
	}
	// The result is already durable; a failed endpoint status write must not
	// drop the stream. The next report or operator view shows the real state.
	if err := s.inventory.SetEndpointStatus(ctx, inst.OrganizationID, inst.EndpointID, status); err != nil {
		s.logger.Warn("更新端点升级状态失败", "endpoint_id", inst.EndpointID, "status", status, "error", err)
	}
	return nil
}

func (s *Server) verifyEndpointVersion(ctx context.Context, inst inventory.AgentInstallation, agentVersion string) {
	if s.rollouts == nil || strings.TrimSpace(agentVersion) == "" {
		return
	}
	if _, err := s.rollouts.ConfirmTargetVerifiedByEndpoint(ctx, inst.OrganizationID, inst.EndpointID, agentVersion); err != nil {
		s.logger.Warn("校验端点新版本失败", "endpoint_id", inst.EndpointID, "agent_version", agentVersion, "error", err)
	}
}
