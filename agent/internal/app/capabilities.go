package app

import (
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// capabilityProbeTimeout bounds one product's capability probe. Version
// detection executes product binaries; a probe that blocks in the OS (for
// example a TCC-gated executable) must not delay the control stream or hide
// the other products' capabilities.
const capabilityProbeTimeout = 4 * time.Second

// aggregateCapabilities collects every registered adapter's capability report.
// Each entry keeps its product ID and that adapter's Descriptor().Version, so
// one product's capability never masks another's. Adapters that need deployment
// settings (for example Hermes integrations.hermes.enabled) receive them through
// the optional CapabilitiesWithSettings seam.
func (a *App) aggregateCapabilities(home string) []*agentv1.AgentCapability {
	settings := integration.HookSettings{
		Enabled:        a.config.Integrations.Hermes.Enabled,
		TimeoutSeconds: a.config.Integrations.Hermes.HookTimeoutSeconds,
		FailClosed:     a.config.Integrations.Hermes.FailClosed,
	}
	// Probe products in parallel so the bounded budget applies to the whole
	// report instead of accumulating per product.
	adapters := a.adapterList()
	results := make([][]adapter.Capability, len(adapters))
	var wg sync.WaitGroup
	for i, agentAdapter := range adapters {
		wg.Add(1)
		go func(i int, agentAdapter integration.Adapter) {
			defer wg.Done()
			results[i] = probeCapabilities(agentAdapter, home, settings)
		}(i, agentAdapter)
	}
	wg.Wait()
	var out []*agentv1.AgentCapability
	for i, agentAdapter := range adapters {
		descriptor := agentAdapter.Descriptor()
		out = append(out, toProtoCapabilities(string(descriptor.ID), descriptor.Version, results[i])...)
	}
	return out
}

// probeCapabilities runs one adapter's capability report with a bounded budget.
func probeCapabilities(agentAdapter integration.Adapter, home string, settings integration.HookSettings) []adapter.Capability {
	type result struct{ caps []adapter.Capability }
	done := make(chan result, 1)
	go func() {
		var caps []adapter.Capability
		if withSettings, ok := agentAdapter.(integration.CapabilitiesWithSettings); ok {
			caps = withSettings.CapabilitiesWithSettings(home, settings)
		} else {
			caps = agentAdapter.Capabilities(home)
		}
		done <- result{caps: caps}
	}()
	select {
	case r := <-done:
		return r.caps
	case <-time.After(capabilityProbeTimeout):
		return []adapter.Capability{{
			Name:   string(agentAdapter.Descriptor().ID) + ".version",
			State:  adapter.CapabilityUnknown,
			Reason: "能力探测超时，未完成检测",
		}}
	}
}

// toProtoCapabilities maps adapter capabilities to the wire report.
func toProtoCapabilities(productID, adapterVersion string, caps []adapter.Capability) []*agentv1.AgentCapability {
	out := make([]*agentv1.AgentCapability, 0, len(caps))
	for _, c := range caps {
		state := agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		reason := c.Reason
		switch c.State {
		case adapter.CapabilitySupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED
		case adapter.CapabilityUnsupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED
		case adapter.CapabilityUnknown:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		case adapter.CapabilityPendingReview:
			// proto 能力枚举没有 pending_review；映射为 UNKNOWN 并在 reason 中
			// 保留语义，避免为单一产品状态修改共享契约。
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
			if strings.TrimSpace(reason) == "" {
				reason = "等待首个 Cursor hook 事件"
			}
		}
		out = append(out, &agentv1.AgentCapability{
			AgentProduct:       productID,
			ProductVersion:     c.ProductVersion,
			AdapterVersion:     adapterVersion,
			Surface:            c.Surface,
			Capability:         c.Name,
			State:              state,
			Actions:            c.Actions,
			Reason:             reason,
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	return out
}
