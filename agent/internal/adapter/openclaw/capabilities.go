package openclaw

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// openclawObserveEvents is the P0 observe catalog. It must stay in sync with
// runtime.registerProductEvents and docs/architecture/openclaw-adapter-hooks.md §3.
var openclawObserveEvents = []string{
	"session_start", "session_end",
	"before_agent_run", "llm_input", "llm_output",
	"before_tool_call", "after_tool_call", "agent_end",
	"message_received", "message_sent",
	"before_compaction", "after_compaction",
	"subagent_spawned", "subagent_ended",
}

// Capabilities reports the honest state of this adapter for a user home.
// No event is reported supported until it has been observed on a real Gateway
// for that version; until then every item is unknown with a reason.
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	return capabilitiesForVersion(version, versionReason)
}

func capabilitiesForVersion(version, versionReason string) []adapter.Capability {
	state := versionState(version)
	versionCap := adapter.Capability{
		Name:           "openclaw.version",
		State:          state,
		Reason:         versionReason,
		ProductVersion: version,
		Surface:        "unknown",
	}
	caps := []adapter.Capability{versionCap}

	switch state {
	case adapter.CapabilityUnsupported:
		caps = append(caps,
			adapter.Capability{
				Name: "hook:bridge", State: adapter.CapabilityUnsupported,
				Reason: "OpenClaw 版本低于最低支持版本 " + MinSupportedVersion, ProductVersion: version, Surface: "unknown",
			},
			adapter.Capability{
				Name: "hook:install", State: adapter.CapabilityUnsupported,
				Reason: "版本不满足安装门槛", ProductVersion: version, Surface: "unknown",
			},
		)
		for _, event := range openclawObserveEvents {
			caps = append(caps, adapter.Capability{
				Name: "hook:observe:" + event, State: adapter.CapabilityUnsupported,
				Reason: "版本不满足最低支持门槛", ProductVersion: version, Surface: "unknown",
			})
		}
		caps = append(caps,
			adapter.Capability{
				Name: "hook:sync:before_tool_call", State: adapter.CapabilityUnsupported,
				Actions: []string{"observe", "block", "redact"},
				Reason:  "版本不满足最低支持门槛", ProductVersion: version, Surface: "unknown",
			},
			adapter.Capability{
				Name: "hook:sync:before_agent_run", State: adapter.CapabilityUnsupported,
				Actions: []string{"observe", "block"},
				Reason:  "版本不满足最低支持门槛", ProductVersion: version, Surface: "unknown",
			},
		)
		return caps
	case adapter.CapabilityUnknown:
		reason := versionReason
		if reason == "" {
			reason = "OpenClaw 版本高于已验证基线，尚未完成兼容检查"
		}
		caps = append(caps,
			adapter.Capability{Name: "hook:bridge", State: adapter.CapabilityUnknown, Reason: reason, ProductVersion: version, Surface: "unknown"},
			adapter.Capability{Name: "hook:install", State: adapter.CapabilityUnknown, Reason: reason, ProductVersion: version, Surface: "unknown"},
		)
		for _, event := range openclawObserveEvents {
			caps = append(caps, adapter.Capability{
				Name: "hook:observe:" + event, State: adapter.CapabilityUnknown,
				Reason: reason, ProductVersion: version, Surface: "unknown",
			})
		}
		caps = append(caps,
			adapter.Capability{
				Name: "hook:sync:before_tool_call", State: adapter.CapabilityUnknown,
				Actions: []string{"observe", "block", "redact"}, Reason: reason,
				ProductVersion: version, Surface: "unknown",
			},
			adapter.Capability{
				Name: "hook:sync:before_agent_run", State: adapter.CapabilityUnknown,
				Actions: []string{"observe", "block"}, Reason: reason,
				ProductVersion: version, Surface: "unknown",
			},
		)
		return caps
	}

	// Verified baseline: the bridge is implemented, but installation and event
	// delivery still need runtime evidence. Task 9 upgrades these after gating.
	caps = append(caps,
		adapter.Capability{
			Name: "hook:bridge", State: adapter.CapabilityUnknown,
			Reason: "桥接插件已实现；安装状态与权限门控尚未检测", ProductVersion: version, Surface: "unknown",
		},
		adapter.Capability{
			Name: "hook:install", State: adapter.CapabilityUnknown,
			Reason: "安装器可用性待检测", ProductVersion: version, Surface: "unknown",
		},
		adapter.Capability{
			Name: "hook:surface:gateway", State: adapter.CapabilityUnknown,
			Reason: "OpenClaw 运行表面未实机区分", ProductVersion: version, Surface: "unknown",
		},
	)
	for _, event := range openclawObserveEvents {
		caps = append(caps, adapter.Capability{
			Name: "hook:observe:" + event, State: adapter.CapabilityUnknown,
			Reason: "尚未在该版本上实机观察到该事件", ProductVersion: version, Surface: "unknown",
		})
	}
	caps = append(caps,
		adapter.Capability{
			Name: "hook:sync:before_tool_call", State: adapter.CapabilityUnknown,
			Actions:        []string{"observe", "block", "redact"},
			Reason:         "阻断与参数改写已在 2026.10.9 实机验证；插件安装与权限门控待检测",
			ProductVersion: version, Surface: "unknown",
		},
		adapter.Capability{
			Name: "hook:sync:before_agent_run", State: adapter.CapabilityUnknown,
			Actions:        []string{"observe", "block"},
			Reason:         "阻断已在 2026.10.9 实机验证；插件安装与权限门控待检测",
			ProductVersion: version, Surface: "unknown",
		},
	)
	return caps
}
