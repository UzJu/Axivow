package agentgrpc

import (
	"context"
	"fmt"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// upgradeOfferSignPayload is the canonical byte sequence an agent verifies for
// an UpgradeOffer. It binds version, OS, arch, artifact digest, deadline and
// job id so none can be swapped independently.
func upgradeOfferSignPayload(version, osName, arch, artifactSHA256 string, deadlineUnixNano int64, jobID string) []byte {
	return []byte(fmt.Sprintf("axivow-upgrade\n%s\n%s\n%s\n%s\n%d\n%s",
		version, osName, arch, artifactSHA256, deadlineUnixNano, jobID))
}

// commandSignPayload is the canonical byte sequence an Agent verifies before
// executing a control command. It binds id, action, target, expiry and reason
// so a replayed or retargeted command cannot be accepted.
func commandSignPayload(cmd *agentv1.ControlCommand) []byte {
	return []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
		cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
		cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
}

// pushPending polls pending endpoint actions and the published policy at a
// fixed interval and pushes changes over the established stream. It stops when
// ctx is cancelled (stream closed) or after a stream send fails.
func (s *Server) pushPending(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, osName, arch, policyVersion string) {
	interval := s.pushInterval
	if interval <= 0 {
		interval = defaultPushInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			version, err := s.deliverPolicyIfChanged(ctx, out, inst, policyVersion)
			if err != nil {
				if out.Err() != nil {
					return
				}
				s.logger.Warn("推送策略快照失败", "endpoint_id", inst.EndpointID, "error", err)
			} else {
				policyVersion = version
			}
			if err := s.deliverPending(ctx, out, inst, osName, arch); err != nil {
				if out.Err() != nil {
					return
				}
				s.logger.Warn("推送待执行端点动作失败", "endpoint_id", inst.EndpointID, "error", err)
			}
		}
	}
}

// deliverPending sends queued endpoint actions as idempotent commands and
// pending upgrade actions as UpgradeOffer frames. An upgrade action without a
// matching release artifact for the Agent's OS/arch is left pending so it
// remains visible for querying and retry.
func (s *Server) deliverPending(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, osName, arch string) error {
	if s.runtime == nil {
		return nil
	}
	actions, err := s.runtime.PendingActionsForEndpoint(ctx, inst.OrganizationID, inst.EndpointID)
	if err != nil {
		return err
	}
	var releases []inventory.AgentRelease
	releasesLoaded := false
	for _, a := range actions {
		if a.Type == "upgrade" {
			if s.releaseLoader == nil {
				continue
			}
			if !releasesLoaded {
				releases, err = s.releaseLoader()
				if err != nil {
					return err
				}
				releasesLoaded = true
			}
			release, ok := inventory.FindRelease(releases, a.Reason, osName, arch)
			if !ok {
				continue
			}
			deadline := time.Now().Add(s.upgradeOfferTTL).UnixNano()
			offer := &agentv1.UpgradeOffer{
				JobId:            a.ID,
				Version:          release.Version,
				Os:               release.OS,
				Architecture:     release.Arch,
				ArtifactSha256:   release.FileSHA256,
				DeadlineUnixNano: deadline,
			}
			// 用 enrollment 下发的同一 policy 公钥签名，Agent 在下载前
			// 校验 offer 未被篡改且仍在期限内。
			if s.signer != nil {
				offer.Signature = s.signer.Sign(upgradeOfferSignPayload(
					offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId))
			}
			if err := out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_UpgradeOffer{UpgradeOffer: offer}}); err != nil {
				return err
			}
			if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
				return err
			}
			continue
		}
		action := agentv1.ControlAction_CONTROL_ACTION_UNSPECIFIED
		switch a.Type {
		case "kill_switch":
			action = agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH
		case "uninstall":
			action = agentv1.ControlAction_CONTROL_ACTION_UNINSTALL
		case "recover":
			action = agentv1.ControlAction_CONTROL_ACTION_RECOVER
		case "scan":
			action = agentv1.ControlAction_CONTROL_ACTION_SCAN
		default:
			continue
		}
		cmd := &agentv1.ControlCommand{
			CommandId:         a.ID,
			Action:            action,
			TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
			TargetId:          a.TargetID,
			Reason:            a.Reason,
			ExpiresAtUnixNano: time.Now().Add(s.commandTTL).UnixNano(),
		}
		if s.signer != nil {
			cmd.Signature = s.signer.Sign(commandSignPayload(cmd))
		}
		if err := out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{Command: cmd}}); err != nil {
			return err
		}
		if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
			return err
		}
	}
	return nil
}
