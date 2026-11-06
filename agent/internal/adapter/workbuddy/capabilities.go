package workbuddy

import "github.com/UzJu/Axivow/agent/internal/adapter"

// verifiedEvents 是社区实测或官方明确描述过 payload 的事件。其余注册事件
// （SessionEnd、SubagentStart、SubagentStop、PostCompact）即使已写入 handler
// 也保持 unknown，直到 WorkBuddy 桌面端实机确认触发与语义。
var verifiedEvents = map[string]bool{
	"SessionStart":      true,
	"UserPromptSubmit":  true,
	"PreToolUse":        true,
	"PostToolUse":       true,
	"PermissionRequest": true,
	"Notification":      true,
	"Stop":              true,
	"PreCompact":        true,
}

// unregisteredEvents 是官方 27 事件名单中不注册、不写配置的 15 个事件，
// 与 ManagedEvents（12 个）共同构成“27 = 12 + 15”的能力表可见性。
var unregisteredEvents = []string{
	"PermissionDenied", "PostToolUseFailure", "StopFailure", "TaskCreated",
	"TaskCompleted", "TeammateIdle", "InstructionsLoaded", "ConfigChange",
	"FileChanged", "CwdChanged", "WorktreeCreate", "WorktreeRemove",
	"Elicitation", "ElicitationResult", "Setup",
}

// staticOnlyReason 记录当前证据级别：真实客户端矩阵只校验了临时 HOME 中的
// settings.json schema（WorkBuddy 5.9.3 是 Electron GUI，无无头 CLI），因此
// 事件能力保持 pending_review，不能宣称 supported 或进入 canary。
const staticOnlyReason = "static_only：VM WorkBuddy 5.9.3 为 Electron GUI，无无头 CLI，仅校验 settings schema，未在真实客户端验证阻断（pending_review）"

// Capabilities 报告 WorkBuddy adapter 在给定用户 home 下的真实能力。
//
// 语义（与 docs/architecture/workbuddy-adapter-hooks.md §1 一致）：
//   - workbuddy.version：由 product.json 的 genieVersion 决定，探测失败为 unknown。
//   - hook:install：数据根存在且 disableAllHooks 未启用即为 supported，表示
//     “可安装条件满足”，不要求已写入 Axivow 条目；未发现数据根为 unknown；
//     被禁用为 unsupported。
//   - hook:runtime：当前版本恒为 unknown；纯能力探测不读取 spool。
//   - hook:<Event>：事件语义已验证且已存在 Axivow handler 时为 pending_review
//     （static_only，阻断未在真实客户端验证）；否则为 unknown；被禁用为
//     unsupported。任何事件都不再报告 supported，避免把 schema 校验当成执行证据。
func Capabilities(home string) []adapter.Capability {
	version := DetectVersion(home)
	paths := ExistingSettingsPaths(home)
	caps := []adapter.Capability{{
		Name:           "workbuddy.version",
		State:          stateForVersion(version),
		Reason:         versionReason(version),
		ProductVersion: version,
		Surface:        "desktop",
	}}
	if len(paths) == 0 {
		caps = append(caps,
			adapter.Capability{Name: "hook:install", State: adapter.CapabilityUnknown, Reason: "未发现 WorkBuddy 数据目录"},
			adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "产品未安装"},
		)
		return append(caps, unregisteredCapabilities(version)...)
	}

	blocked := ""
	installed := map[string]bool{}
	for _, path := range paths {
		if reason, ok := hookPolicyBlockReason(path); ok {
			blocked = reason
		}
		for event := range InstalledEvents(path) {
			installed[event] = true
		}
	}

	installState := adapter.CapabilitySupported
	if blocked != "" {
		installState = adapter.CapabilityUnsupported
	}
	caps = append(caps,
		adapter.Capability{Name: "hook:install", State: installState, Reason: blocked, ProductVersion: version, Surface: "desktop"},
		// 当前版本恒为 unknown：能力探测不读取 spool，无法证明运行面工作。
		adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "当前版本恒为 unknown：能力探测不读取 spool", ProductVersion: version, Surface: "desktop"},
	)

	for _, event := range ManagedEvents {
		state := adapter.CapabilityUnknown
		reason := "事件在 WorkBuddy 桌面端未实机验证"
		switch {
		case blocked != "":
			state = adapter.CapabilityUnsupported
			reason = blocked
		case verifiedEvents[event] && installed[event]:
			state = adapter.CapabilityPendingReview
			reason = staticOnlyReason
		case verifiedEvents[event]:
			state = adapter.CapabilityUnknown
			reason = "已验证语义但尚未安装"
		}
		// pending_review 仍声明预期动作（便于控制台展示），但状态本身不允许
		// 进入 canary 或执行；unknown/unsupported 不声明任何动作。
		var actions []string
		if state == adapter.CapabilitySupported || state == adapter.CapabilityPendingReview {
			actions = []string{"observe"}
			if event == "PreToolUse" || event == "UserPromptSubmit" {
				actions = append(actions, "block")
			}
		}
		caps = append(caps, adapter.Capability{
			Name:           "hook:" + event,
			State:          state,
			Reason:         reason,
			Actions:        actions,
			ProductVersion: version,
			Surface:        "desktop",
		})
	}
	return append(caps, unregisteredCapabilities(version)...)
}

// unregisteredCapabilities 列出官方 27 事件名单中不注册、不写配置、只在能力表
// 出现的 15 个事件。它们始终为 unknown：从未注册，disableAllHooks 也不改变
// “未支持”这一事实。策略引用这些事件必须得到明确的“未支持事件”。
func unregisteredCapabilities(version string) []adapter.Capability {
	caps := make([]adapter.Capability, 0, len(unregisteredEvents))
	for _, event := range unregisteredEvents {
		caps = append(caps, adapter.Capability{
			Name:           "hook:" + event,
			State:          adapter.CapabilityUnknown,
			Reason:         "官方名单事件：未注册、未实机验证",
			ProductVersion: version,
			Surface:        "desktop",
		})
	}
	return caps
}

func stateForVersion(version string) adapter.CapabilityState {
	if version == "" {
		return adapter.CapabilityUnknown
	}
	return adapter.CapabilitySupported
}

func versionReason(version string) string {
	if version == "" {
		return "未探测到 WorkBuddy product.json 的 genieVersion"
	}
	return ""
}
