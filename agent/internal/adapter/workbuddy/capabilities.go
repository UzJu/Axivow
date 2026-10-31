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

// Capabilities 报告 WorkBuddy adapter 在给定用户 home 下的真实能力。
//
// 语义（与 docs/architecture/workbuddy-adapter-hooks.md §1 一致）：
//   - workbuddy.version：由 product.json 的 genieVersion 决定，探测失败为 unknown。
//   - hook:install：数据根存在且 disableAllHooks 未启用即为 supported，表示
//     “可安装条件满足”，不要求已写入 Axivow 条目；未发现数据根为 unknown；
//     被禁用为 unsupported。
//   - hook:runtime：首个真实 hook 事件到达前始终为 unknown。
//   - hook:<Event>：事件语义已验证且已存在 Axivow handler 才为 supported；
//     否则为 unknown；被禁用为 unsupported。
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
		return caps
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
		// 首个事件到达前没有本地证据可证明运行面工作。
		adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "等待首个 hook 事件", ProductVersion: version, Surface: "desktop"},
	)

	for _, event := range ManagedEvents {
		state := adapter.CapabilityUnknown
		reason := "事件在 WorkBuddy 桌面端未实机验证"
		switch {
		case blocked != "":
			state = adapter.CapabilityUnsupported
			reason = blocked
		case verifiedEvents[event] && installed[event]:
			state = adapter.CapabilitySupported
			reason = ""
		case verifiedEvents[event]:
			state = adapter.CapabilityUnknown
			reason = "已验证语义但尚未安装"
		}
		actions := []string{"observe"}
		if state == adapter.CapabilitySupported && (event == "PreToolUse" || event == "UserPromptSubmit") {
			actions = append(actions, "block")
		}
		if state == adapter.CapabilitySupported && event == "PreToolUse" {
			actions = append(actions, "redact")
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
