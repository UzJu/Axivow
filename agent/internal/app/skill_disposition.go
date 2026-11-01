package app

import (
	"time"

	"github.com/UzJu/Axivow/agent/internal/remediation"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// handleSkillDisposition executes an operator-approved quarantine, delete or
// restore. The command path and hash are re-validated locally; an agent never
// acts on a path it cannot prove belongs to a known skills root and to the
// approved content version.
func (a *App) handleSkillDisposition(cmd *agentv1.ControlCommand, result *agentv1.ActionResult) *agentv1.ActionResult {
	if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.Reason = "Skill 处置只支持端点级目标"
		return result
	}
	fields := cmd.GetParameters().GetFields()
	text := func(key string) string {
		if fields == nil {
			return ""
		}
		return fields[key].GetStringValue()
	}
	homes := a.discoveryHomes()
	opts := remediation.Options{
		AssetID:     text("asset_id"),
		SourcePath:  text("source_path"),
		ContentHash: text("content_hash"),
		CommandID:   cmd.CommandId,
		Homes:       homes,
		Workspaces:  a.discoveryWorkspaces(homes),
		Now:         time.Now().UTC(),
	}
	var outcome remediation.Result
	switch cmd.Action {
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_QUARANTINE:
		outcome = remediation.Quarantine(opts)
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_DELETE:
		outcome = remediation.Delete(opts)
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_RESTORE:
		outcome = remediation.Restore(text("quarantine_command_id"), homes, opts.Now)
	default:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.Reason = "不支持的 Skill 处置动作"
		return result
	}

	result.Reason = outcome.Reason
	result.Details = stringDetails(outcome.Details)
	switch outcome.Status {
	case remediation.StatusApplied:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
	case remediation.StatusRestored:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_RECOVERED
	case remediation.StatusUnsupported:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
	default:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
	}
	if result.Status == agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED ||
		result.Status == agentv1.ActionStatus_ACTION_STATUS_RECOVERED {
		if a.scanNow != nil {
			select {
			case a.scanNow <- struct{}{}:
			default:
			}
		}
	}
	return result
}

func stringDetails(values map[string]string) *structpb.Struct {
	if len(values) == 0 {
		return nil
	}
	fields := make(map[string]*structpb.Value, len(values))
	for key, value := range values {
		fields[key] = structpb.NewStringValue(value)
	}
	return &structpb.Struct{Fields: fields}
}
