package app

import (
	"os"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// capabilityHome picks a real user home for capability probing. The daemon
// runs as root; os.UserHomeDir() would probe /var/root and report installed
// Hooks/Mods as unknown even when the user integration exists.
func (a *App) capabilityHome() string {
	if homes := a.discoveryHomes(); len(homes) > 0 {
		return homes[0]
	}
	home, _ := os.UserHomeDir()
	return home
}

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
	var out []*agentv1.AgentCapability
	for _, agentAdapter := range a.adapterList() {
		descriptor := agentAdapter.Descriptor()
		// 需要部署设置的产品只探测一次：优先使用 CapabilitiesWithSettings，
		// 缺少该 seam 时才回退到 Adapter.Capabilities。
		var caps []adapter.Capability
		if withSettings, ok := agentAdapter.(integration.CapabilitiesWithSettings); ok {
			caps = withSettings.CapabilitiesWithSettings(home, settings)
		} else {
			caps = agentAdapter.Capabilities(home)
		}
		out = append(out, toProtoCapabilities(string(descriptor.ID), descriptor.Version, caps)...)
	}
	return out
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
