package app

import (
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// aggregateCapabilities collects every registered adapter's capability report.
// Each entry keeps its product ID and that adapter's Descriptor().Version, so
// one product's capability never masks another's.
func (a *App) aggregateCapabilities(home string) []*agentv1.AgentCapability {
	var out []*agentv1.AgentCapability
	for _, agentAdapter := range a.adapterList() {
		descriptor := agentAdapter.Descriptor()
		out = append(out, toProtoCapabilities(string(descriptor.ID), descriptor.Version, agentAdapter.Capabilities(home))...)
	}
	return out
}

// toProtoCapabilities maps adapter capabilities to the wire report.
func toProtoCapabilities(productID, adapterVersion string, caps []adapter.Capability) []*agentv1.AgentCapability {
	out := make([]*agentv1.AgentCapability, 0, len(caps))
	for _, c := range caps {
		state := agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		switch c.State {
		case adapter.CapabilitySupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED
		case adapter.CapabilityUnsupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED
		case adapter.CapabilityUnknown:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		}
		out = append(out, &agentv1.AgentCapability{
			AgentProduct:       productID,
			ProductVersion:     c.ProductVersion,
			AdapterVersion:     adapterVersion,
			Surface:            c.Surface,
			Capability:         c.Name,
			State:              state,
			Actions:            c.Actions,
			Reason:             c.Reason,
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	return out
}
