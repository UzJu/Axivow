package agentgrpc

import (
	"context"
	"strings"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type recordingCapabilityInventory struct {
	inventory.Store
	saved []inventory.Capability
}

func (r *recordingCapabilityInventory) SetEndpointCapabilities(_ context.Context, _, _ string, caps []inventory.Capability) error {
	r.saved = append([]inventory.Capability(nil), caps...)
	return nil
}

func TestHandleCapabilitiesIsolatesProfileReadFailureFromEventRows(t *testing.T) {
	store := &recordingCapabilityInventory{}
	srv := &Server{inventory: store}
	errMsg := "无法读取 profile package.json：open C:\\Users\\test\\.dsh\\profiles\\web\\package.json: The system cannot find the file specified."
	report := &agentv1.CapabilityReport{
		Capabilities: []*agentv1.AgentCapability{
			{
				AgentProduct: "deepseek-harness",
				Surface:      "plugin",
				Capability:   "hook:install",
				State:        agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED,
				Reason:       errMsg,
			},
			{
				AgentProduct: "deepseek-harness",
				Surface:      "plugin",
				Capability:   "hook:observe:agent/created",
				State:        agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED,
				Reason:       errMsg,
			},
			{
				AgentProduct: "deepseek-harness",
				Surface:      "plugin",
				Capability:   "hook:observe:tool/call",
				State:        agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED,
				Reason:       errMsg,
			},
			{
				AgentProduct: "deepseek-harness",
				Surface:      "plugin",
				Capability:   "hook:sync:tools/pre-execute",
				State:        agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED,
				Reason:       errMsg,
			},
		},
	}

	inst := inventory.AgentInstallation{OrganizationID: "org-1", EndpointID: "ep-1"}
	if err := srv.handleCapabilities(context.Background(), inst, report); err != nil {
		t.Fatalf("handleCapabilities: %v", err)
	}
	if len(store.saved) != 4 {
		t.Fatalf("saved capabilities = %d, want 4", len(store.saved))
	}
	for _, cap := range store.saved {
		if cap.Capability == "hook:install" {
			if !strings.Contains(cap.Reason, "package.json") {
				t.Fatalf("hook:install should keep profile diagnostic, got %q", cap.Reason)
			}
			continue
		}
		if cap.Reason != "" {
			t.Fatalf("%s leaked profile diagnostic: %q", cap.Capability, cap.Reason)
		}
	}
}
