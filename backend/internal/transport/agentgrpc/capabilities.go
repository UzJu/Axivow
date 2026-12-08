package agentgrpc

import (
	"context"
	"strings"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// sanitizeCapabilityReason strips profile-level manifest/directory survey
// diagnostics from per-event hook capabilities so an uninitialized profile
// error on one profile never broadcasts onto unrelated observed events.
func sanitizeCapabilityReason(capability, reason string) string {
	if reason == "" {
		return ""
	}
	if strings.HasPrefix(capability, "hook:observe:") || strings.HasPrefix(capability, "hook:sync:") {
		if strings.Contains(reason, "profile package.json") || strings.Contains(reason, "Harness profile 目录不存在") {
			return ""
		}
	}
	return reason
}

// handleCapabilities persists the endpoint's reported capability matrix.
func (s *Server) handleCapabilities(ctx context.Context, inst inventory.AgentInstallation, report *agentv1.CapabilityReport) error {
	if report == nil {
		return nil
	}
	caps := make([]inventory.Capability, 0, len(report.Capabilities))
	for _, c := range report.Capabilities {
		state := "unknown"
		switch c.State {
		case agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED:
			state = "supported"
		case agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED:
			state = "unsupported"
		case agentv1.CapabilityState_CAPABILITY_STATE_MANAGED_OVERRIDE:
			state = "managed_override"
		case agentv1.CapabilityState_CAPABILITY_STATE_PERMISSION_DENIED:
			state = "permission_denied"
		case agentv1.CapabilityState_CAPABILITY_STATE_PLANNED:
			state = "planned"
		case agentv1.CapabilityState_CAPABILITY_STATE_FAILED:
			state = "failed"
		}
		caps = append(caps, inventory.Capability{
			AgentProduct:   c.AgentProduct,
			ProductVersion: c.ProductVersion,
			AdapterVersion: c.AdapterVersion,
			Surface:        c.Surface,
			Capability:     c.Capability,
			State:          state,
			Actions:        c.Actions,
			Reason:         sanitizeCapabilityReason(c.Capability, c.Reason),
		})
	}
	return s.inventory.SetEndpointCapabilities(ctx, inst.OrganizationID, inst.EndpointID, caps)
}
