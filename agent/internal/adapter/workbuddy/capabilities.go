package workbuddy

import "github.com/UzJu/Axivow/agent/internal/adapter"

// verifiedEvents 是官方明确描述过 payload 且完成真实客户端派发验证的事件。
// 2026-12-11 在 CLI 2.191.0 上实测：SessionStart/UserPromptSubmit/PreToolUse/
// PostToolUse/Stop 来自 print 回合；SubagentStart/SubagentStop 来自 Agent 工具
// 子代理回合；PreCompact/PostCompact 来自 --autocompact 自动压缩；
// PermissionRequest/Notification 来自 TUI 权限提示；SessionEnd 来自 TUI
// Ctrl-D（reason=prompt_input_exit）。
var verifiedEvents = map[string]bool{
	"SessionStart":      true,
	"SessionEnd":        true,
	"SubagentStart":     true,
	"SubagentStop":      true,
	"UserPromptSubmit":  true,
	"PreToolUse":        true,
	"PostToolUse":       true,
	"PermissionRequest": true,
	"Notification":      true,
	"Stop":              true,
	"PreCompact":        true,
	"PostCompact":       true,
}

// unregisteredEvents 是官方 27 事件名单中不注册、不写配置的 15 个事件，
// 与 ManagedEvents（12 个）共同构成“27 = 12 + 15”的能力表可见性。
var unregisteredEvents = []string{
	"PermissionDenied", "PostToolUseFailure", "StopFailure", "TaskCreated",
	"TaskCompleted", "TeammateIdle", "InstructionsLoaded", "ConfigChange",
	"FileChanged", "CwdChanged", "WorktreeCreate", "WorktreeRemove",
	"Elicitation", "ElicitationResult", "Setup",
}

// clientVerifiedReason 记录当前证据级别：12 个注册事件均已在 CLI 2.191.0
// 真实回合中观测到派发（print/TUI，2026-12-11），但桌面端表面与同步阻断
// 仍未逐一验证，因此事件能力保持 pending_review，不能宣称 supported。
const clientVerifiedReason = "CLI 2.191.0 真实回合已观测派发（2026-12-11）；桌面端表面与阻断能力未验证（pending_review）"

// Capabilities 报告 WorkBuddy adapter 在给定用户 home 下的真实能力。
//
// 语义（与 docs/architecture/workbuddy-adapter-hooks.md §1 一致）：
//   - workbuddy.version：由 product.json 的 genieVersion 决定，探测失败为 unknown。
//   - hook:install：数据根存在且 disableAllHooks 未启用即为 supported，表示
//     “可安装条件满足”，不要求已写入 Axivow 条目；未发现数据根为 unknown；
//     被禁用为 unsupported。
//   - hook:runtime：当前版本恒为 unknown；纯能力探测不读取 spool。
//   - hook:<Event>：事件语义已验证且已存在 Axivow handler 时为 pending_review
//     （CLI 2.191.0 真实回合已观测派发，桌面端表面与阻断未验证）；否则为
//     unknown；被禁用为 unsupported。任何事件都不再报告 supported，避免把
//     派发观测当成全部表面与阻断能力的执行证据。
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
			reason = clientVerifiedReason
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
