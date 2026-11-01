package openclaw

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// openclawObserveEvents is the P0 observe catalog. It must stay in sync with
// runtime.RegisterProductEvents and docs/architecture/openclaw-adapter-hooks.md §3.
var openclawObserveEvents = []string{
	"session_start", "session_end",
	"before_agent_run", "llm_input", "llm_output",
	"before_tool_call", "after_tool_call", "agent_end",
	"message_received", "message_sent",
	"before_compaction", "after_compaction",
	"subagent_spawned", "subagent_ended",
}

// conversationEvents require plugins.entries.<id>.hooks.allowConversationAccess.
var conversationEvents = map[string]bool{
	"before_agent_run": true, "llm_input": true, "llm_output": true,
	"agent_end": true, "before_compaction": true, "after_compaction": true,
	"subagent_spawned": true, "subagent_ended": true,
}

// GateReport is the observed OpenClaw plugin gating state for one user home.
type GateReport struct {
	Version            string
	VersionState       adapter.CapabilityState
	PluginsEnabled     bool
	PluginAllowed      bool
	PluginDenied       bool
	EntryEnabled       bool
	ConversationAccess bool
	State              string
	Reason             string
}

// GateState reads OpenClaw's own configuration and reports whether the Axivow
// plugin can receive events. It never treats a missing permission as safe.
func GateState(home string) GateReport {
	version, versionReason := DetectVersion(home)
	return gateStateForVersion(home, version, versionReason)
}

func gateStateForVersion(home, version, versionReason string) GateReport {
	report := GateReport{Version: version, VersionState: versionState(version), State: "unknown", Reason: versionReason}
	switch report.VersionState {
	case adapter.CapabilityUnsupported:
		report.State = "unsupported_version"
		return report
	case adapter.CapabilityUnknown:
		report.State = "untested_version"
		return report
	}
	exe, binaryReason := findOpenClawBinary(home)
	if exe == "" {
		report.State = "unavailable"
		report.Reason = binaryReason
		return report
	}
	plugins, err := configGetObject(context.Background(), exe, home, ConfigPath(home), "plugins")
	if err != nil {
		report.State = "unknown"
		report.Reason = err.Error()
		return report
	}
	if plugins == nil {
		report.State = "not_installed"
		report.Reason = "OpenClaw plugins 配置不存在"
		return report
	}
	report.PluginsEnabled = boolValue(plugins["enabled"], true)
	if !report.PluginsEnabled {
		report.State = "disabled"
		report.Reason = "plugins.enabled=false"
		return report
	}
	allow := stringValues(plugins["allow"])
	deny := stringValues(plugins["deny"])
	report.PluginAllowed = len(allow) == 0 || containsString(allow, AxivowPluginID)
	report.PluginDenied = containsString(deny, AxivowPluginID)
	if report.PluginDenied {
		report.State = "denied"
		report.Reason = "plugins.deny 包含 " + AxivowPluginID
		return report
	}
	if !report.PluginAllowed {
		report.State = "not_allowed"
		report.Reason = "plugins.allow 未包含 " + AxivowPluginID
		return report
	}
	entries, _ := plugins["entries"].(map[string]any)
	entry, _ := entries[AxivowPluginID].(map[string]any)
	if entry == nil {
		report.State = "not_installed"
		report.Reason = "plugins.entries 缺少 " + AxivowPluginID
		return report
	}
	report.EntryEnabled = boolValue(entry["enabled"], true)
	if !report.EntryEnabled {
		report.State = "entry_disabled"
		report.Reason = "插件条目未启用"
		return report
	}
	hooks, _ := entry["hooks"].(map[string]any)
	report.ConversationAccess = boolValue(hooks["allowConversationAccess"], false)
	report.State = "ok"
	return report
}

// Capabilities reports the honest state of this adapter for a user home.
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	return capabilitiesWithGate(version, versionReason, GateState(home))
}

func capabilitiesForVersion(version, versionReason string) []adapter.Capability {
	return capabilitiesWithGate(version, versionReason, GateReport{Version: version, VersionState: versionState(version)})
}

func capabilitiesWithGate(version, versionReason string, gate GateReport) []adapter.Capability {
	state := versionState(version)
	caps := []adapter.Capability{{
		Name: "openclaw.version", State: state, Reason: versionReason,
		ProductVersion: version, Surface: "unknown",
	}}

	if state != adapter.CapabilitySupported {
		reason := versionReason
		if reason == "" {
			reason = "OpenClaw 版本高于已验证基线，尚未完成兼容检查"
		}
		if state == adapter.CapabilityUnsupported {
			reason = "OpenClaw 版本低于最低支持版本 " + MinSupportedVersion
		}
		caps = appendAll(caps, state, reason, version, false, false)
		return caps
	}

	gateState := capabilityStateForGate(gate.State)
	reason := gate.Reason
	if gateState == adapter.CapabilitySupported {
		reason = "插件已启用且权限满足"
	}
	caps = appendAll(caps, gateState, reason, version, gateState == adapter.CapabilitySupported, gate.ConversationAccess)
	return caps
}

func appendAll(caps []adapter.Capability, state adapter.CapabilityState, reason, version string, gatesOK, conversationAccess bool) []adapter.Capability {
	caps = append(caps,
		adapter.Capability{Name: "hook:bridge", State: state, Reason: reason, ProductVersion: version, Surface: "gateway"},
		adapter.Capability{Name: "hook:install", State: state, Reason: reason, ProductVersion: version, Surface: "gateway"},
		adapter.Capability{Name: "hook:surface:gateway", State: state, Reason: reason, ProductVersion: version, Surface: "gateway"},
	)
	for _, event := range openclawObserveEvents {
		eventState := state
		eventReason := reason
		if state == adapter.CapabilitySupported && conversationEvents[event] && !conversationAccess {
			eventState = adapter.CapabilityUnsupported
			eventReason = "缺少 plugins.entries." + AxivowPluginID + ".hooks.allowConversationAccess"
		}
		caps = append(caps, adapter.Capability{
			Name: "hook:observe:" + event, State: eventState, Actions: []string{"observe"},
			Reason: eventReason, ProductVersion: version, Surface: "gateway",
		})
	}
	toolState := state
	if state == adapter.CapabilitySupported && !gatesOK {
		toolState = adapter.CapabilityUnsupported
	}
	caps = append(caps,
		adapter.Capability{
			Name: "hook:sync:before_tool_call", State: toolState,
			Actions: []string{"observe", "block", "redact"},
			Reason:  reason, ProductVersion: version, Surface: "gateway",
		},
	)
	agentState := toolState
	agentReason := reason
	if state == adapter.CapabilitySupported && !conversationAccess {
		agentState = adapter.CapabilityUnsupported
		agentReason = "缺少 allowConversationAccess，无法读取代理运行上下文"
	}
	caps = append(caps,
		adapter.Capability{
			Name: "hook:sync:before_agent_run", State: agentState,
			Actions: []string{"observe", "block"},
			Reason:  agentReason, ProductVersion: version, Surface: "gateway",
		},
		// 内置规则控制点已映射，但 OpenClaw 未完成实机验证：规则可以执行，
		// 结果只能是 observe/would_block，不得宣称 block。
		adapter.Capability{
			Name: "rules:builtin", State: adapter.CapabilityUnknown,
			Reason:         "内置规则控制点已映射到 before_tool_call/after_tool_call/before_agent_run，但未实机验证；只记录 observe/would_block，不宣称 block",
			ProductVersion: version, Surface: "gateway",
		},
	)
	return caps
}

// capabilityStateForGate maps a gate report state to a capability state.
// Unknown/unreadable states stay unknown; explicit blocks are unsupported.
func capabilityStateForGate(state string) adapter.CapabilityState {
	switch state {
	case "ok":
		return adapter.CapabilitySupported
	case "disabled", "denied", "not_allowed", "entry_disabled", "not_installed", "unsupported_version":
		return adapter.CapabilityUnsupported
	default:
		return adapter.CapabilityUnknown
	}
}

func boolValue(value any, fallback bool) bool {
	if v, ok := value.(bool); ok {
		return v
	}
	return fallback
}

func stringValues(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
