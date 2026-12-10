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
// DetectVersion runs once and feeds both the version state and the gate check;
// probing it twice could exceed the per-product capability budget on 4.15.
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	return capabilitiesWithGate(version, versionReason, gateStateForVersion(home, version, versionReason))
}

func capabilitiesForVersion(version, versionReason string) []adapter.Capability {
	return capabilitiesWithGate(version, versionReason, GateReport{Version: version, VersionState: versionState(version)})
}

func capabilitiesWithGate(version, versionReason string, gate GateReport) []adapter.Capability {
	state := versionState(version)
	// 旧版兼容模式：4.15 已验证观察采集，但没有 before_agent_run、也不需要
	// allowConversationAccess。只降级这两处，不把整份能力标成 unsupported。
	legacy := state == adapter.CapabilitySupported && compareVersions(version, MinSupportedVersion) < 0
	versionCapReason := versionReason
	if legacy {
		versionCapReason = "旧版兼容模式（2026.4.x）：已验证观察采集，阻断未验证"
	}
	caps := []adapter.Capability{{
		Name: "openclaw.version", State: state, Reason: versionCapReason,
		ProductVersion: version, Surface: "unknown",
	}}

	if state != adapter.CapabilitySupported {
		reason := versionReason
		if reason == "" {
			reason = "OpenClaw 版本高于已验证基线，尚未完成兼容检查"
		}
		if state == adapter.CapabilityUnsupported {
			reason = "OpenClaw 版本低于兼容基线 " + LegacySupportedVersion
		}
		caps = appendAll(caps, state, reason, version, false, false, false)
		return caps
	}

	gateState := capabilityStateForGate(gate.State)
	reason := gate.Reason
	if gateState == adapter.CapabilitySupported {
		reason = "插件已启用且权限满足"
	}
	caps = appendAll(caps, gateState, reason, version, gateState == adapter.CapabilitySupported, gate.ConversationAccess, legacy)
	return caps
}

func appendAll(caps []adapter.Capability, state adapter.CapabilityState, reason, version string, gatesOK, conversationAccess, legacy bool) []adapter.Capability {
	caps = append(caps,
		adapter.Capability{Name: "hook:bridge", State: state, Reason: reason, ProductVersion: version, Surface: "gateway"},
		adapter.Capability{Name: "hook:install", State: state, Reason: reason, ProductVersion: version, Surface: "gateway"},
		adapter.Capability{Name: "hook:surface:gateway", State: state, Reason: reason, ProductVersion: version, Surface: "gateway"},
	)
	for _, event := range openclawObserveEvents {
		eventState := state
		eventReason := reason
		if state == adapter.CapabilitySupported {
			switch {
			case legacy && event == "before_agent_run":
				// 4.15 及更早没有该 hook；用户输入由 llm_input 回退派生。
				eventState = adapter.CapabilityUnsupported
				eventReason = legacyAgentRunReason
			case conversationEvents[event] && !conversationAccess && !legacy:
				eventState = adapter.CapabilityUnsupported
				eventReason = "缺少 plugins.entries." + AxivowPluginID + ".hooks.allowConversationAccess"
			}
		}
		caps = append(caps, adapter.Capability{
			Name: "hook:observe:" + event, State: eventState, Actions: []string{"observe"},
			Reason: eventReason, ProductVersion: version, Surface: "gateway",
		})
	}
	toolState := state
	toolReason := reason
	// 2026.10.9 只有 deny_observed：spool 的 after_tool_call.error 为
	// explicit_deny，不是 sentinel 执行证据。2026.12.5 在 2026-12-08 的 Linux VM
	// 真实客户端对照中完成了 sentinel deny：受保护文件未写入，并记录
	// AxivowPolicyDecision。只有该版本的 before_tool_call 阻断能力为 supported；
	// 其他版本的阻断能力保持 pending_review，不能进入 canary/执行。
	if state == adapter.CapabilitySupported && !gatesOK {
		toolState = adapter.CapabilityUnsupported
	}
	toolActions := []string{"observe", "block"}
	if state == adapter.CapabilitySupported {
		switch {
		case !gatesOK:
			toolActions = nil
		case denyVerified(version):
			toolActions = []string{"observe", "block"}
			toolReason = openclawDenyVerifiedReason
		default:
			toolActions = []string{"observe"}
			toolReason = openclawDenyObservedReason
		}
	}
	caps = append(caps,
		adapter.Capability{
			Name: "hook:sync:before_tool_call", State: toolState,
			Actions: toolActions,
			Reason:  toolReason, ProductVersion: version, Surface: "gateway",
		},
		blockCapability("hook:block:before_tool_call", state, gatesOK, version, reason),
	)
	agentState := toolState
	agentReason := toolReason
	agentActions := []string{"observe", "block"}
	if state == adapter.CapabilitySupported && legacy {
		// 旧版没有 before_agent_run，同步点与 observe 都不存在。
		agentState = adapter.CapabilityUnsupported
		agentReason = legacyAgentRunReason
		agentActions = nil
	} else if state == adapter.CapabilitySupported && !conversationAccess {
		agentState = adapter.CapabilityUnsupported
		agentReason = "缺少 allowConversationAccess，无法读取代理运行上下文"
		agentActions = nil
	} else if state == adapter.CapabilitySupported {
		agentActions = []string{"observe"}
		agentReason = openclawDenyObservedReason
	}
	if agentState != adapter.CapabilitySupported {
		agentActions = nil
	}
	caps = append(caps,
		adapter.Capability{
			Name: "hook:sync:before_agent_run", State: agentState,
			Actions: agentActions,
			Reason:  agentReason, ProductVersion: version, Surface: "gateway",
		},
	)
	return caps
}

const (
	openclawDenyObservedReason = "deny_observed：VM 2026.10.9 在 spool after_tool_call.error 观察到 explicit_deny；不是 sentinel 执行验证，仅部分证据，不宣称 block 已验证"
	openclawDenyVerifiedReason = "deny_verified：2026-12-08 Linux VM OpenClaw 2026.12.5 真实客户端 sentinel deny 对照通过（目标文件未写入，记录 AxivowPolicyDecision）"
	openclawBlockPendingReason = "deny_observed 仅部分证据：真实客户端矩阵未完成 sentinel 执行对照，阻断能力保持 pending_review，不进入 canary/执行"
	legacyAgentRunReason       = "OpenClaw 2026.4.x 没有 before_agent_run（2026.5.12 起提供）；旧版用户输入由 llm_input 回退派生"
)

// denyVerified reports whether this exact OpenClaw release completed the
// real-client sentinel deny comparison. Versions above the baseline stay
// unknown until the same check runs; do not infer from version ordering.
func denyVerified(version string) bool {
	return version == DenyVerifiedVersion
}

// blockCapability 把 OpenClaw 的阻断能力与 hook 运行时可用性分开上报。
// hook 可用（supported）不等于阻断已验证；只有 DenyVerifiedVersion 的
// before_tool_call 有 sentinel deny 证据，其他版本最多 pending_review。
func blockCapability(name string, hookState adapter.CapabilityState, gatesOK bool, version, reason string) adapter.Capability {
	capability := adapter.Capability{
		Name: name, State: adapter.CapabilityPendingReview, Actions: []string{"block"},
		Reason: openclawBlockPendingReason, ProductVersion: version, Surface: "gateway",
	}
	switch hookState {
	case adapter.CapabilityUnsupported, adapter.CapabilityUnknown:
		capability.State = hookState
		capability.Actions = nil
		if reason != "" {
			capability.Reason = reason
		}
	case adapter.CapabilitySupported:
		switch {
		case !gatesOK:
			capability.State = adapter.CapabilityUnsupported
			capability.Actions = nil
			capability.Reason = openclawDenyObservedReason
		case denyVerified(version):
			capability.State = adapter.CapabilitySupported
			capability.Actions = []string{"block"}
			capability.Reason = openclawDenyVerifiedReason
		}
	}
	return capability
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
