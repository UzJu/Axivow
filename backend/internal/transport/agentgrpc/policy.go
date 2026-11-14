package agentgrpc

import (
	"context"
	"fmt"
	"strings"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// capabilityEgressPolicy is reported by agents that understand
// spec.runtime.egress. Installations without it must receive the bundle
// variant that omits the field: older agents reject unknown fields.
const capabilityEgressPolicy = "policy:egress:v1"

// includeEgressPolicy reports whether this installation may receive the egress
// section. A capability-unaware store yields false, which keeps the legacy
// bundle and never withholds the whole policy.
func (s *Server) includeEgressPolicy(ctx context.Context, inst inventory.AgentInstallation) bool {
	caps, gated, err := s.endpointCapabilities(ctx, inst)
	if err != nil || !gated {
		return false
	}
	for _, c := range caps {
		if strings.EqualFold(c.Capability, capabilityEgressPolicy) &&
			strings.EqualFold(strings.TrimSpace(c.State), "supported") {
			return true
		}
	}
	return false
}

// deliverPolicy sends the latest published policy bundle (if any) as a signed
// snapshot and returns the version it delivered (empty when none exists).
func (s *Server) deliverPolicy(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation) (string, error) {
	if s.policies == nil {
		return "", nil
	}
	yamlText, version, ok, err := s.policies.PublishedPolicyBundleVariant(ctx, inst.OrganizationID, s.includeEgressPolicy(ctx, inst))
	if err != nil || !ok {
		return "", err
	}
	if err := s.sendPolicySnapshot(out, version, yamlText); err != nil {
		return "", err
	}
	return version, nil
}

// deliverPolicyIfChanged re-reads the published policy bundle and sends a
// signed snapshot only when the version differs from lastVersion. It returns
// the version the connection is now known to hold.
func (s *Server) deliverPolicyIfChanged(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, lastVersion string) (string, error) {
	if s.policies == nil {
		return lastVersion, nil
	}
	yamlText, version, ok, err := s.policies.PublishedPolicyBundleVariant(ctx, inst.OrganizationID, s.includeEgressPolicy(ctx, inst))
	if err != nil || !ok {
		return lastVersion, err
	}
	if version == lastVersion {
		return lastVersion, nil
	}
	if err := s.sendPolicySnapshot(out, version, yamlText); err != nil {
		return lastVersion, err
	}
	return version, nil
}

// sendPolicySnapshot signs and sends one policy snapshot. The signed payload
// must stay byte-identical to the Agent's PolicySignPayload:
// "axivow-policy\n<version>\n<expiry>\n<yaml>".
func (s *Server) sendPolicySnapshot(out *sendQueue, version, yamlText string) error {
	expires := time.Now().Add(policySnapshotTTL).UnixNano()
	payload := policySignPayload(version, expires, []byte(yamlText))
	var signature []byte
	if s.signer != nil {
		signature = s.signer.Sign(payload)
	}
	return out.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Policy{Policy: &agentv1.PolicySnapshot{
			PolicyVersion:     version,
			Revision:          version,
			PolicyYaml:        []byte(yamlText),
			Signature:         signature,
			ExpiresAtUnixNano: expires,
		}},
	})
}

// policySignPayload is the canonical byte sequence an agent verifies. It binds
// the version, expiry and YAML together so none can be swapped independently.
func policySignPayload(version string, expiresAtUnixNano int64, yaml []byte) []byte {
	return []byte(fmt.Sprintf("axivow-policy\n%s\n%d\n", version, expiresAtUnixNano) + string(yaml))
}
