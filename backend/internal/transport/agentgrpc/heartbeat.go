package agentgrpc

import (
	"context"
	"math"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// handleHeartbeat 更新端点在线状态与 last_seen，并把 Agent 上报的
// policy_version、spool_depth 落库；上报字段不会被静默丢弃。
func (s *Server) handleHeartbeat(ctx context.Context, inst inventory.AgentInstallation, hello *agentv1.AgentHello, hb *agentv1.AgentHeartbeat) error {
	var policyVersion string
	var spoolDepth int64
	var hostname string
	if hb != nil {
		policyVersion = hb.PolicyVersion
		spoolDepth = int64(hb.SpoolDepth)
		if hb.SpoolDepth > math.MaxInt64 {
			spoolDepth = math.MaxInt64
		}
		hostname = inventory.NormalizeHostname(hb.Hostname)
	}
	auth, _ := authContextFrom(ctx)
	if err := s.inventory.RecordHeartbeat(ctx, inst.OrganizationID, inst.EndpointID, inventory.EndpointHeartbeat{
		InstallationID: inst.InstallationID,
		TokenHash:      auth.TokenHash,
		Status:         inventory.EndpointOnline,
		AgentVersion:   hello.AgentVersion,
		PolicyVersion:  policyVersion,
		SpoolDepth:     spoolDepth,
		Hostname:       hostname,
	}); err != nil {
		return err
	}
	// The Agent process restarts into the new version, so a restarted target is
	// confirmed by the version this connection reports in AgentHello.
	s.verifyEndpointVersion(ctx, inst, hello.AgentVersion)
	return nil
}
