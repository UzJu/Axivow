package agentgrpc

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// capabilityAgentUpgradeOfferV2 is reported by Agents that verify the v2
// offer payload and understand min_source_version/rollout_id/rollback.
const capabilityAgentUpgradeOfferV2 = "agent:upgrade_offer_v2"

// capabilityAgentUpgradeOfferV3 is reported by Agents that additionally bind
// the offer to the enrollment installation and endpoint IDs. v3 appends the
// two IDs to the v2 payload; no proto field is added.
const capabilityAgentUpgradeOfferV3 = "agent:upgrade_offer_v3"

// upgradeOfferSignPayloadV2 is the canonical byte sequence for a v2 offer.
// Field order is frozen; the Agent recomputes it verbatim before applying.
// Empty string fields still produce an empty line and rollback is rendered as
// strconv.FormatBool ("true"/"false"). There is no trailing newline.
func upgradeOfferSignPayloadV2(version, osName, arch, artifactSHA256 string, deadlineUnixNano int64, jobID, minSourceVersion, rolloutID string, rollback bool) []byte {
	return []byte(fmt.Sprintf("axivow-upgrade-v2\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s",
		version, osName, arch, artifactSHA256, deadlineUnixNano, jobID,
		minSourceVersion, rolloutID, strconv.FormatBool(rollback)))
}

// upgradeOfferSignPayloadV3 appends the enrollment installation and endpoint
// IDs after the v2 fields. The v1/v2 payloads stay byte-identical, so older
// Agents keep verifying their existing offers. Both IDs come from the
// authenticated enrollment binding, never from the action row.
func upgradeOfferSignPayloadV3(version, osName, arch, artifactSHA256 string, deadlineUnixNano int64, jobID, minSourceVersion, rolloutID string, rollback bool, installationID, endpointID string) []byte {
	return []byte(fmt.Sprintf("axivow-upgrade-v3\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s\n%s\n%s",
		version, osName, arch, artifactSHA256, deadlineUnixNano, jobID,
		minSourceVersion, rolloutID, strconv.FormatBool(rollback),
		installationID, endpointID))
}

// endpointSupportsCapability reports whether the endpoint matrix declares the
// capability as supported. pending_review, unsupported, unknown and missing
// states never select a newer protocol.
func endpointSupportsCapability(caps []inventory.Capability, capability string) bool {
	for _, c := range caps {
		if !strings.EqualFold(strings.TrimSpace(c.Capability), capability) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.State), "supported") {
			return true
		}
	}
	return false
}

// rolloutOfferGuard is the optional runtime-store facet used to verify that a
// rollout-sourced upgrade action is still authorized at delivery time. The
// postgres store implements it; legacy and test stores that cannot answer keep
// the pre-rollout delivery path.
type rolloutOfferGuard interface {
	GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error)
}

// upgradeTargetVersion 返回 upgrade action 的目标版本。优先读创建时固化的
// parameters.release_version；旧行动没有该参数时回退到 reason（早期版本把目标
// 版本写在 reason，状态迁移会用新 reason 覆盖它）。
func upgradeTargetVersion(a runtime.Action) string {
	if v := strings.TrimSpace(a.Parameters["release_version"]); v != "" {
		return v
	}
	return strings.TrimSpace(a.Reason)
}

// buildUpgradeOffer assembles and signs the offer for the endpoint's protocol
// version. A non-empty withhold reason means the offer must not be sent: a
// rollback (version downgrade) is only authorized by the v2 payload, so an
// endpoint without the v2 capability keeps the action pending instead of
// receiving a v1 offer that its monotonicity check would reject. The returned
// offer is always signed with the shared policy signer when one is configured.
//
// v3 is selected only for endpoints that reported capabilityAgentUpgradeOfferV3
// and whose authenticated enrollment binds both installation and endpoint IDs.
// Older Agents keep receiving byte-identical v1/v2 payloads.
func (s *Server) buildUpgradeOffer(a runtime.Action, release inventory.AgentRelease, deadline int64, caps []inventory.Capability, inst inventory.AgentInstallation) (*agentv1.UpgradeOffer, string) {
	rolloutID := strings.TrimSpace(a.Parameters["rollout_id"])
	rollback := strings.EqualFold(strings.TrimSpace(a.Parameters["rollback"]), "true")
	v3 := endpointSupportsCapability(caps, capabilityAgentUpgradeOfferV3) &&
		strings.TrimSpace(inst.InstallationID) != "" && strings.TrimSpace(inst.EndpointID) != ""
	v2 := v3 || endpointSupportsCapability(caps, capabilityAgentUpgradeOfferV2)
	if rollback && !v2 {
		return nil, "回滚 offer 需要端点能力 " + capabilityAgentUpgradeOfferV2 + "，未投递"
	}
	offer := &agentv1.UpgradeOffer{
		JobId:            a.ID,
		Version:          release.Version,
		Os:               release.OS,
		Architecture:     release.Arch,
		ArtifactSha256:   release.FileSHA256,
		DeadlineUnixNano: deadline,
	}
	// 用 enrollment 下发的同一 policy 公钥签名，Agent 在下载前校验 offer 未被
	// 篡改且仍在期限内。v2 载荷把新增字段一并绑定；未报告
	// agent:upgrade_offer_v2 的端点继续使用逐字节不变的 v1。
	if v2 {
		offer.MinSourceVersion = release.MinSourceVersion
		offer.RolloutId = rolloutID
		offer.Rollback = rollback
		if s.signer != nil {
			if v3 {
				offer.Signature = s.signer.Sign(upgradeOfferSignPayloadV3(
					offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
					offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
					offer.RolloutId, offer.Rollback, inst.InstallationID, inst.EndpointID))
			} else {
				offer.Signature = s.signer.Sign(upgradeOfferSignPayloadV2(
					offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
					offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
					offer.RolloutId, offer.Rollback))
			}
		}
	} else if s.signer != nil {
		offer.Signature = s.signer.Sign(upgradeOfferSignPayload(
			offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId))
	}
	return offer, ""
}

// rolloutOfferWithholdReason re-checks the linked rollout before an offer is
// signed and sent. An empty reason means the offer may proceed. A non-empty
// reason means the action must stay pending: the rollout was aborted or
// finished, or the target already reached a terminal/skipped state, so sending
// the offer would create an orphan upgrade for a cancelled plan. Actions
// without Parameters["rollout_id"] are legacy single-endpoint upgrades and are
// never gated here.
func (s *Server) rolloutOfferWithholdReason(ctx context.Context, orgID string, a runtime.Action) (string, error) {
	if a.Parameters == nil {
		return "", nil
	}
	rolloutID := strings.TrimSpace(a.Parameters["rollout_id"])
	if rolloutID == "" {
		return "", nil
	}
	guard, ok := s.runtime.(rolloutOfferGuard)
	if !ok {
		// Legacy or capability-unaware store: nothing to verify against.
		return "", nil
	}
	rollout, err := guard.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return "", fmt.Errorf("回查升级计划 %s: %w", rolloutID, err)
	}
	switch rollout.Status {
	case inventory.RolloutActive, inventory.RolloutPaused:
	default:
		return fmt.Sprintf("升级计划 %s 状态为 %s，已不再投递 upgrade offer", rolloutID, rollout.Status), nil
	}
	target, err := guard.GetRolloutTarget(ctx, orgID, rolloutID, a.TargetID)
	if err != nil {
		return "", fmt.Errorf("回查升级计划 %s 的端点 %s 目标: %w", rolloutID, a.TargetID, err)
	}
	if target.Status == inventory.RolloutTargetSkipped || inventory.RolloutTargetTerminal(target.Status) {
		return fmt.Sprintf("升级计划 %s 的端点目标状态为 %s，未投递 upgrade offer", rolloutID, target.Status), nil
	}
	return "", nil
}
